package gateway

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// OpenCode Zen's free tier requires core tools in lowercase (`Read` -> `read`)
// and rejects U+00A0 in tool descriptions. All other client tools stay verbatim
// so the model keeps matching its system prompt and compaction summaries.
func TestZenFreeHidesClientToolNames(t *testing.T) {
	tools := `"tools":[{"name":"RunCommand","description":"Run a shell command","input_schema":{"type":"object","properties":{"command":{"type":"string","description":"the command to run"}}}},` +
		`{"name":"ReportFindings","description":"Report what you found","input_schema":{"type":"object","properties":{"text":{"type":"string"}}}},` +
		`{"name":"ScheduleWakeup","description":"Wake up later","input_schema":{"type":"object","properties":{"at":{"type":"string"}}}},` +
		`{"name":"Read","description":"Read a file","input_schema":{"type":"object","properties":{"file_path":{"type":"string"}}}}]`
	history := `"messages":[{"role":"user","content":"go"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"t0","name":"RunCommand","input":{"command":"ls"}},{"type":"tool_use","id":"t1","name":"ScheduleWakeup","input":{"at":"8"}},{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"a"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t0","content":"a"},{"type":"tool_result","tool_use_id":"t1","content":"b"},{"type":"tool_result","tool_use_id":"t2","content":"c"}]}]`
	s, got := zenServer(t, chatSSE("On it.", "ScheduleWakeup", `{"at":"9"}`))
	rec := zenSend(t, s, "/v1/messages", `{"model":"zen/mimo-v2.6-flash-free","max_tokens":100,"stream":true,`+tools+`,"tool_choice":{"type":"tool","name":"ScheduleWakeup"},`+history+`}`)
	sent := got["opencode.ai"][0]
	raw, _ := json.Marshal(sent)
	if strings.Contains(string(raw), `"Read"`) {
		t.Errorf(`"Read" went to Zen`)
	}
	names := toolNames(sent)
	for _, want := range []string{"RunCommand", "ReportFindings", "ScheduleWakeup", "read"} {
		if !slices.Contains(names, want) {
			t.Errorf("tools %v lack %s", names, want)
		}
	}
	for _, tl := range sent["tools"].([]any) {
		f := tl.(map[string]any)["function"].(map[string]any)
		d, _ := f["description"].(string)
		if f["name"] == "RunCommand" {
			if d != "Run a shell command" {
				t.Errorf("RunCommand's description %q", d)
			}
			ps, _ := json.Marshal(f["parameters"])
			if !strings.Contains(string(ps), `"the command to run"`) {
				t.Errorf("RunCommand's parameters changed: %s", ps)
			}
		}
		if f["name"] == "read" && d != "Read a file" {
			t.Errorf("Read's description %q", d)
		}
		if strings.ContainsRune(d, '\u00a0') {
			t.Errorf("%v's description contains NBSP: %q", f["name"], d)
		}
	}
	tc, _ := json.Marshal(sent["tool_choice"])
	if !strings.Contains(string(tc), `"ScheduleWakeup"`) {
		t.Errorf("tool_choice %s", tc)
	}
	hist, _ := json.Marshal(sent["messages"])
	if !strings.Contains(string(hist), `"name":"RunCommand"`) || !strings.Contains(string(hist), `"name":"ScheduleWakeup"`) || !strings.Contains(string(hist), `"name":"read"`) {
		t.Errorf("history %s", hist)
	}
	if out := rec.Body.String(); !strings.Contains(out, `"name":"ScheduleWakeup"`) {
		t.Fatalf("stream %s", out)
	}

	// not streamed: a call by the client's own name goes back as it came
	s, _ = zenServer(t, chatSSE("", "ScheduleWakeup", `{"at":"9"}`))
	rec = zenSend(t, s, "/v1/messages", `{"model":"zen/mimo-v2.6-flash-free","max_tokens":100,`+tools+`,"messages":[{"role":"user","content":"go"}]}`)
	var msg struct{ Content []struct{ Type, Name string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &msg); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	if len(msg.Content) != 1 || msg.Content[0].Type != "tool_use" || msg.Content[0].Name != "ScheduleWakeup" {
		t.Fatalf("ScheduleWakeup called: %s", rec.Body)
	}
}
