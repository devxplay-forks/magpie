package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// openCodeSeed names the conversation a request to OpenCode's gateway is a
// turn of, for its x-opencode-session (provider.OpenCodeClient): the
// client's own x-opencode-session when it sent one, else the session the
// client names (X-Magpie-Session, Codex's session_id, Claude Code's
// session, Pi's affinity: sessionOf), else the body's prompt_cache_key
// (Codex's thread), else how the conversation opens
// (conversationID). OpenCode itself sends one session id for every turn of
// a session (packages/core/src/session/affinity.ts), and Zen and Go route
// a session to the backend that has its prompt cached: every turn of one
// conversation names the same, and two conversations never one. Without
// the cache key, two of Codex's conversations in one folder, which open on
// the same environment message, were one session.
func openCodeSeed(in http.Header, body []byte) string {
	if v := strings.TrimSpace(in.Get("x-opencode-session")); v != "" {
		return v
	}
	if v := sessionOf(in); v != "" {
		return v
	}
	if k := strings.TrimSpace(topGet(body, "prompt_cache_key").String()); k != "" {
		return "prompt_cache_key\x00" + k
	}
	return conversationID(in, body)
}

// openCodeLineage is the session a request to OpenCode's gateway is a
// turn of, and the session that one is a subagent of ("" for none), as
// seeds for provider.OpenCodeClient: OpenCode sends a child session's
// requests under its own id, with its parent's beside it
// (packages/core/src/session/model-request.ts). OpenCode's own client
// names both (x-opencode-session-id and x-opencode-parent-session-id);
// Claude Code names a subagent in x-claude-code-agent-id under its
// conversation's session, and the subagent that spawned it in
// x-claude-code-parent-agent-id; Codex names a subagent thread's parent
// in its turn metadata (parent_thread_id).
func openCodeLineage(in http.Header, body []byte) (session, parent string) {
	if id := strings.TrimSpace(in.Get("x-opencode-session-id")); id != "" {
		parent = strings.TrimSpace(in.Get("x-opencode-parent-session-id"))
		if parent == "" {
			parent = strings.TrimSpace(in.Get("x-parent-session-id"))
		}
		return id, parent
	}
	session = openCodeSeed(in, body)
	if agent, of := subagentOf(in); agent != "" {
		parent = session
		if of != "" {
			parent = session + "\x00agent\x00" + of
		}
		return session + "\x00agent\x00" + agent, parent
	}
	if m := requestSessionMetadata(in, body); m.Parent != "" && m.Parent != session && m.Source == "subagent" {
		return session, strings.TrimSpace(m.Parent)
	}
	return session, ""
}

// logOpenCodeRefusal writes a WARN-level summary to magpie's log when
// OpenCode's gateway refuses a request (HTTP >= 400): safe request metadata
// (no keys, proxy creds, prompt text, or tool descriptions), tool-hygiene
// flags (NBSP / fn_<12-hex>), and a peeked snippet of the reply body so 429s
// can be diagnosed without enabling MAGPIE_DEBUG.
func logOpenCodeRefusal(p provider.Provider, req *http.Request, res *http.Response, body []byte) {
	var names []string
	for k := range req.Header {
		names = append(names, strings.ToLower(k))
	}
	slices.Sort(names)
	session := "missing"
	if v := req.Header.Get("x-opencode-session"); v != "" {
		session = v[:min(len(v), 16)] + "…"
		if len(v) >= 16 && strings.HasPrefix(v, "ses_") {
			if low, err := strconv.ParseUint(v[13:16], 16, 16); err == nil {
				cnt := 0xfff - low
				if cnt == 0 {
					session += " (cnt=0/fff!)"
				} else {
					session += fmt.Sprintf(" (cnt=%d)", cnt)
				}
			}
		}
		for k, v := range p.Headers {
			// ${sessionId} in it is each conversation's own
			if strings.EqualFold(k, "x-opencode-session") && !strings.Contains(v, provider.SessionPlaceholder) && !strings.Contains(v, provider.ThreadPlaceholder) {
				session += " (the provider's own header: one session for every conversation)"
			}
		}
	}
	proxy := "direct"
	if raw := strings.TrimSpace(p.Proxy); raw != "" {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			proxy = u.Host
		} else {
			proxy = "configured"
		}
	}
	enc := req.Header.Get("Content-Encoding")
	if enc == "" {
		enc = "plain"
	}
	ra, cfRay, reqID := "-", "-", "-"
	reply := "-"
	if res != nil {
		if v := strings.TrimSpace(res.Header.Get("Retry-After")); v != "" {
			ra = v
		}
		if v := strings.TrimSpace(res.Header.Get("CF-Ray")); v != "" {
			cfRay = v
		}
		for _, hk := range []string{"X-Request-Id", "Request-Id"} {
			if v := strings.TrimSpace(res.Header.Get(hk)); v != "" {
				reqID = v
				break
			}
		}
		if res.Body != nil {
			b, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
			res.Body = readCloser{io.MultiReader(bytes.NewReader(b), res.Body), res.Body}
			if s := strings.Join(strings.Fields(string(b)), " "); s != "" {
				reply = clipRunes(s, 300)
			}
		}
	}
	model, msgs, maxTok, toolInfo := openCodeBodySummary(body)
	status := 0
	if res != nil {
		status = res.StatusCode
	}
	log.Printf("opencode: WARN %s answered %d to %s %s%s; model=%s; msgs=%d; max_tok=%d; x-opencode-session=%s; ua=%q; proxy=%s; enc=%s; body=%dB; wire=%dB; retry-after=%s; cf-ray=%s; req-id=%s; tools=%s; headers sent: %s; reply=%s",
		p.ID, status, req.Method, req.URL.Host, req.URL.Path, model, msgs, maxTok, session, req.Header.Get("User-Agent"), proxy, enc, len(body), req.ContentLength, ra, cfRay, reqID, toolInfo, strings.Join(names, ", "), reply)
}

// openCodeBodySummary returns safe diagnostics from the uncompressed request
// JSON (model, message count, output cap, and tool names + hygiene flags)
// without logging prompt text, tool descriptions, or schemas.
func openCodeBodySummary(body []byte) (model string, msgs, maxTok int, tools string) {
	var doc struct {
		Model               string            `json:"model"`
		Messages            []json.RawMessage `json:"messages"`
		Input               []json.RawMessage `json:"input"`
		MaxCompletionTokens int               `json:"max_completion_tokens"`
		MaxTokens           int               `json:"max_tokens"`
		MaxOutputTokens     int               `json:"max_output_tokens"`
		Tools               []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Function    *struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"function"`
		} `json:"tools"`
	}
	if len(body) == 0 || json.Unmarshal(body, &doc) != nil {
		return "-", 0, 0, "unparsed"
	}
	model = doc.Model
	if model == "" {
		model = "-"
	}
	msgs = len(doc.Messages)
	if msgs == 0 {
		msgs = len(doc.Input)
	}
	switch {
	case doc.MaxCompletionTokens > 0:
		maxTok = doc.MaxCompletionTokens
	case doc.MaxTokens > 0:
		maxTok = doc.MaxTokens
	case doc.MaxOutputTokens > 0:
		maxTok = doc.MaxOutputTokens
	}
	var tnames []string
	hasNBSP, hasFn12 := false, false
	for _, tl := range doc.Tools {
		name, desc := tl.Name, tl.Description
		if tl.Function != nil {
			if tl.Function.Name != "" {
				name = tl.Function.Name
			}
			if tl.Function.Description != "" {
				desc = tl.Function.Description
			}
		}
		if name != "" {
			tnames = append(tnames, name)
			if isFn12Hex(name) {
				hasFn12 = true
			}
		}
		if strings.ContainsRune(desc, '\u00a0') {
			hasNBSP = true
		}
	}
	tools = fmt.Sprintf("%d(nbsp=%t,fn12=%t", len(doc.Tools), hasNBSP, hasFn12)
	if len(tnames) > 0 {
		tools += ",names=" + clipRunes(strings.Join(tnames, ","), 300)
	}
	tools += ")"
	return model, msgs, maxTok, tools
}

func isFn12Hex(name string) bool {
	if len(name) != 15 || !strings.EqualFold(name[:3], "fn_") {
		return false
	}
	for i := 3; i < 15; i++ {
		c := name[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// errorKeys are the fields any error an API answers carries, in its own
// body or in an error object of it: a body none of them name says nothing
// of why.
var errorKeys = []string{"error", "message", "msg", "code", "type", "param", "detail", "reason", "description"}

// openCodeBare is said in the 502 openCodeBareRefusal makes of a bare 400,
// for restAfterMarked to rest nobody for it.
const openCodeBare = "which is no error, not an API reply"

// openCodeBareRefusal is res as the 502 it stands for, when OpenCode's
// gateway answers a request with a 400 whose body is no error at all:
// {"model":"deepseek-v4.1-flash"}, the model's name and nothing else
// (#3740, s-leeq), with nothing in or out and no reply id. The same
// request is answered some seconds later (s-leeq's timelines: four to six
// 400s over 13s to 25s, then a 200 of the same prompt), so it is read as
// the 502 such a failure is: a group's next member is asked, and a lone
// provider is asked again within its patience, which outlasts that
// window, where the 400 ended the turn at once. It is tied to the request
// (in s-leeq's day, 30 of 214 requests carrying ~246K tokens of tools
// failed so and none of 420 carrying under 1K), so nobody rests for it
// (restAfterMarked): the key goes on serving the requests it serves. A
// 400 that names anything, as the missing x-opencode-session refusal
// does, goes on as it came, as does a body that isn't a JSON object.
func openCodeBareRefusal(req *http.Request, res *http.Response) *http.Response {
	if res == nil || res.StatusCode != http.StatusBadRequest || res.Body == nil ||
		req == nil || !provider.OpenCodeURL(req.URL.String()) {
		return res
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	// what wasn't read is read after what was: a body is never cut
	res.Body = readCloser{io.MultiReader(bytes.NewReader(b), res.Body), res.Body}
	var v map[string]any
	if len(b) == 64<<10 || json.Unmarshal(bytes.TrimSpace(b), &v) != nil {
		return res
	}
	for _, k := range errorKeys {
		if _, ok := v[k]; ok {
			return res
		}
	}
	return asBadGateway(res, "", "answered "+res.Status+" with "+clipRunes(strings.TrimSpace(string(b)), 200)+", "+openCodeBare)
}
