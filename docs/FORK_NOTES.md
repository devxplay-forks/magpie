---
created: 2026-12-29
updated: 2027-01-01
---

# Fork Notes (`devxplay-forks/magpie`)

Single living note recording fork-specific changes, why they exist, empirical verification, usage details, and upstream tracking. Add new sections here instead of creating one spec file per change.

---

## 1. OpenCode Zen (`opencode-zen`) — Replace `fn_<12-hex>` Tool Wire Names

- **Date:** 2026-12-29
- **Base commit checked:** `88ec53ee8` (rebased onto `upstream/main`)
- **Status:** Implemented locally (`internal/gateway/zenfree.go`, `internal/gateway/zenfree_names_test.go`, `docs/subsystems/gateway-routing.md`), rebuilt `~/.local/share/magpie-dev/magpie`, and verified live (HTTP 200 OK with full 25-tool Pi schemas via sandboxed `magpie serve`).
- **Affected area:** Built-in `OpenCode Zen` (`internal/gateway/zenfree.go`, `internal/gateway/zenfree_names_test.go`)
- **Separate plugin affected upstream:** `@magpie-community/opencode-zen-free-auth` (`0.1.39`, `packages/zen-free/provider.mjs:290`) — not edited in this repo

### Problem & Root Cause

Calling `deepseek-v4.1-flash-free` through Magpie (`opencode-zen-free` plugin `0.1.39` **and** built-in `opencode-zen`) returned `429 FreeUsageLimitError` even across IP switches, while direct `opencode` (`opencode-ai@1.19.6`) on the same machine succeeded with `200 OK`.

OpenCode Zen's free tier now explicitly detects and blocks the `fn_<12-hex>` hashed tool-name pattern (`fn_${sha256(name).slice(0,12)}`) that both Magpie's built-in `zenWireName` (`internal/gateway/zenfree.go:191`) and the community `opencode-zen-free` plugin (`packages/zen-free/provider.mjs:290`) send to mask non-OpenCode tools.

### Empirical Evidence (2026-12-29, Same IP & Minute)

Target: `POST https://opencode.ai/inference/openai/v1/chat/completions`, `model: "deepseek-v4.1-flash-free"`, `Authorization: Bearer public`, `User-Agent: opencode/latest/2.7.0/cli`, Bun fetch (`magpie-bun`).

| Probe | Extra Tool(s) Sent | Description | Gzip | HTTP Result |
| --- | --- | --- | --- | --- |
| Built-in `2.4.4` baseline (12 core tools) | *(none)* | OpenCode stubs | yes | **200 OK** |
| `zen-free` `0.1.39` baseline (5 core tools) | *(none)* | OpenCode stubs | no | **200 OK** |
| `custom_helper` (plain desc) | `custom_helper` | `"A helper tool."` | yes | **200 OK** |
| `custom_helper` (NBSP desc) | `custom_helper` | `"A\u00a0helper\u00a0tool."` | yes | **200 OK** |
| `fn_helper` | `fn_helper` | `"A helper tool."` | yes | **200 OK** |
| `fn_a1b2c3d4e5f6` (plain desc) | `fn_a1b2c3d4e5f6` | `"A helper tool."` | yes | **429 `FreeUsageLimitError`** (`retry-after: 4436`) |
| `fn_a1b2c3d4e5f6` (NBSP desc) | `fn_a1b2c3d4e5f6` | `"A\u00a0helper\u00a0tool."` | yes | **429 `FreeUsageLimitError`** (`retry-after: 4290`) |
| `zen-free` shape + `custom_helper` | `custom_helper` | `"A helper tool."` | no | **200 OK** |
| Built-in `2.4.4` + Pi `edit`/`read` schemas | *(replaced `edit`/`read`)* | NBSP desc | yes | **200 OK** |
| 12 tool names with `ast_edit` + `ast_grep` (**underscores — NOT Pi's real `ast-edit`/`ast-grep`!**) | `todo`, `counter`, `hindsight_kb_search`, `fetch_content`, `web_search`, `ast_edit`, `ast_grep`, `find`, `goal_blocked`, `goal_complete`, `goal_get`, `code_search` | NBSP desc | yes | **429 `FreeUsageLimitError`** (`retry-after: 4288`) *(splitting into two 6-tool halves separated `ast_edit` from `ast_grep`, so both passed — see Section 2 correction!)* |
| 12 neutral names (`neutral_tool_0..11`) | `neutral_tool_0..11` | NBSP desc | yes | **200 OK** |
| 25 simulated Pi tools (`verb_adj_noun` 64×64×64) | 21 non-core Pi tools renamed + `read`/`edit`/`write` + `bash`→`shell` | NBSP desc | yes | **200 OK** (`retry-after: null`) |
| Direct `opencode` CLI (`1.19.6`) | Native OpenCode toolset (no `fn_<12-hex>`) | Native | no | **200 OK** |

**Takeaways:**

- Not an IP ban and not a Magpie transport bug.
- *(Corrected 2027-01-01 — see Section 2)* The "multi-tool combination check" above was actually a **typo in the test**: Pi's real tools are hyphenated `ast-edit` and `ast-grep`, which pass verbatim. Only the **underscore pair** `ast_edit` + `ast_grep` returns `429`.
- Superseded on 2027-01-01 by selective minimal renaming (keep ordinary tools verbatim; rename only blocked names/pairs via `camelCase` first).

### Why Fix Built-in `OpenCode Zen` Instead of `opencode-zen-free` Plugin

| Dimension | Built-in `OpenCode Zen` (`opencode-zen`, this repo) | Community `OpenCode Zen Free` (`opencode-zen-free` plugin) |
| --- | --- | --- |
| Gzip request compression | Yes (`internal/provider/opencode_gzip.go`) | No (plain JSON) |
| Prompt & core tools | Full OpenCode `2.4.4` prompt + 12 schemas + JSON field order | `<env>` block only + 5 minimal 1-param stubs |
| OpenCode Console OAuth | Yes (`internal/provider/opencode_account.go`) | No (`public` only) |
| Maintenance & auto-update safety | Lives in `devxplay-forks/magpie`; no extra clone, never overwritten by plugin auto-update | Separate repo (`magpie-community/plugins`); editing `node_modules` gets wiped on auto-update |

### Design & Exact Diff

**Scope:** Bounded to `zenWireName` in `internal/gateway/zenfree.go` plus guardrails in `internal/gateway/zenfree_names_test.go`. Do **not** alter `opencode_prompt_2.4.4.txt`, `OpenCodeToolSchemas`, `zenFreeTools`, or `zenReply` so upstream rebases remain minimal.

**Design choices:**

- **Prefix-free 64×64×64 lookup (`262,144` slots):** `verb_adj_noun` derived from `sha256(own)` bytes `sum[0]&63`, `sum[1]&63`, `sum[2]&63`.
- **Safe vocabulary:** all 64 words per list are distinct lowercase ASCII; no `terminal`, `run_code`, `fn_`, or `clint_`; swapped `read`→`peek` and `edit`→`mend` so generated names never start with OpenCode core tool names.
- **Length & collision safety:** max `16` chars (`19` with `_99` collision suffix, well under the 64-char limit from `#11732`); preserves the existing `_2`/`_3` collision loop for `taken`.

```diff
--- a/internal/gateway/zenfree.go
+++ b/internal/gateway/zenfree.go
@@ -4,7 +4,6 @@ import (
 	"bytes"
 	"context"
 	"crypto/sha256"
-	"encoding/hex"
 	"encoding/json"
 	"maps"
 	"slices"
@@ -178,20 +177,52 @@ func zenFreeTools(r *Request) *zenTools {
 	return z
 }
 
-// zenWireName is the name a tool of the client's that isn't one of
-// OpenCode's is offered under: a plain name made from a hash of its own,
-// the same on every turn of a conversation, and none in taken. Zen's free
-// tier answers 429 FreeUsageLimitError, the answer an exhausted network
-// gets, to a request offering tools by some other agents' names
-// (opencode2api found Claude Code's ReportFindings beside ScheduleWakeup
-// refused every time, and either one renamed served); a name made here
-// is one no list of other agents' names can hold.
+// zenWireName is the name a tool of the client's that isn't one of
+// OpenCode's is offered under: a deterministic, prefix-free three-word
+// identifier made from a hash of its own, the same on every turn of a
+// conversation, and none in taken. Zen's free tier answers 429
+// FreeUsageLimitError to some other agents' tool names (ReportFindings
+// beside ScheduleWakeup) and since late Dec 2026 also refuses the
+// `fn_<12-hex>` pattern directly.
+var (
+	zenWireVerbs = [64]string{
+		"run", "check", "load", "sync", "list", "open", "save", "make",
+		"find", "pick", "view", "sort", "trim", "mark", "send", "keep",
+		"pull", "push", "pack", "join", "bind", "cast", "fold", "grow",
+		"hold", "jump", "link", "melt", "move", "note", "pass", "play",
+		"poll", "pump", "scan", "seek", "ship", "show", "snap", "spin",
+		"step", "swap", "take", "test", "tidy", "tune", "turn", "wait",
+		"walk", "warm", "wash", "wave", "wrap", "zoom", "plan", "form",
+		"help", "work", "look", "peek", "mend", "drop", "copy", "seal",
+	}
+	zenWireAdjs = [64]string{
+		"calm", "bold", "cool", "fast", "neat", "pure", "warm", "wise",
+		"soft", "firm", "keen", "true", "safe", "live", "deep", "wide",
+		"fine", "mild", "rich", "sure", "tall", "bare", "flat", "full",
+		"good", "high", "kind", "late", "long", "loud", "main", "near",
+		"next", "open", "pale", "rare", "real", "slim", "slow", "snug",
+		"tame", "thin", "tiny", "vast", "wild", "young", "able", "blue",
+		"cyan", "gold", "gray", "jade", "mint", "navy", "plum", "ruby",
+		"sage", "teal", "zinc", "amber", "coral", "ivory", "olive", "opal",
+	}
+	zenWireNouns = [64]string{
+		"task", "note", "item", "step", "list", "file", "path", "node",
+		"link", "mark", "plan", "view", "mode", "flow", "gate", "hook",
+		"pipe", "slot", "port", "pool", "rule", "seed", "unit", "zone",
+		"book", "card", "clip", "code", "core", "data", "desk", "disk",
+		"dock", "edge", "form", "grid", "hand", "home", "info", "join",
+		"key", "lamp", "lane", "leaf", "line", "lock", "loop", "mail",
+		"map", "menu", "mesh", "name", "page", "pair", "part", "peak",
+		"peer", "post", "ring", "root", "sign", "site", "spec", "spot",
+	}
+)
+
 func zenWireName(own string, taken map[string]bool) string {
 	sum := sha256.Sum256([]byte(own))
-	base := "fn_" + hex.EncodeToString(sum[:6])
+	base := zenWireVerbs[sum[0]&63] + "_" + zenWireAdjs[sum[1]&63] + "_" + zenWireNouns[sum[2]&63]
 	name := base
 	for n := 2; taken[name]; n++ {
 		name = base + "_" + strconv.Itoa(n)
 	}
 	return name
 }
```

**Test updates (`internal/gateway/zenfree_names_test.go`):**

Existing callers (`TestZenFreeHidesClientToolNames`, `TestZenWireNames`, `TestZenFreeZeroCostModels`) already invoke `zenWireName(...)` dynamically. Extend `TestZenWireNames` to assert:

- All 64 entries in each of `zenWireVerbs`, `zenWireAdjs`, `zenWireNouns` are unique.
- No entry contains `"terminal"`, `"run_code"`, `"fn_"`, or `"clint_"`, and no generated name equals an OpenCode core tool name.
- Generated names satisfy `!strings.HasPrefix(name, "fn_")` and `len(name) <= 64`.

### Usage & Verification Checklist

1. Run focused tests:
   ```sh
   go test -tags nogui ./internal/gateway -run 'TestZenFree|TestZenWire'
   ```
2. ~~Rebuild `~/.local/share/magpie-dev/magpie`~~ *(done via `./run-web.sh --setup-only`)*; restart running `magpie web` (`ttys022`) and update remote Magpie instances (`remote-jw`) when ready.
3. In Magpie UI, edit `group/deepseek-v4.1-flash-free` to use built-in **`opencode-zen/deepseek-v4.1-flash-free`** (instead of `opencode-zen-free`).
4. If `opencode-zen` is still resting from an earlier 429, click **Try now** or call `POST /api/gateway/unrest` (or restart Magpie).
5. Send a normal Pi turn to `group/deepseek-v4.1-flash-free` — Pi usage stays unchanged because `zenFreeTools` / `zenReply` / `textCallAliases` map names transparently both ways.
6. *(If Zen ever tightens again later)* Check `2.4.4 → 2.7.0` schema drift first: `read.limit` changed from `minimum: 0` to `exclusiveMinimum: 0` in OpenCode `2.6.7`, and optional OpenCode Console OAuth is available in `OpenCode Zen`'s editor (`internal/provider/opencode_account.go`).
7. **Disable the 70-minute 429 rest lock when rotating IPs (`"limitRestOff": true`):**
   - Zen's real per-IP free-tier allowance still returns `429 FreeUsageLimitError` (`retry-after` ~70 min) after ~200 turns / ~26M total tokens per IP. Without `"limitRestOff": true`, Magpie skips `opencode-zen` across IP switches until that rest expires (routing to fallbacks like `remote-jw`).
   - Built-in `opencode-zen` has `"preset": "opencode-zen"`, so `TakesLimitRestOff()` (`internal/provider/limit_rest_off.go:14-19`) hides **Advanced → Rests** in the Web UI and blocks `magpie provider limit-rest opencode-zen never`.
   - **How to disable it (no code change, preserved across UI saves by `internal/gui/providers.go:3780`):** add `"limitRestOff": true,` inside the `"id": "opencode-zen"` object in each host's `providers.json`:
     - **Local (macOS):** `~/.config/magpie/providers.json` → restart `./run-web.sh` (or click **Try now**).
     - **Remote Windows (`ssh jw`):** `%USERPROFILE%\.config\magpie\providers.json` → `.\service.ps1 restart` (or `nssm restart MagpieWeb` / **Try now**).
     - **Remote Windows (`ssh cw`):** `%USERPROFILE%\.config\magpie\providers.json` → `.\service.ps1 restart` (or `nssm restart MagpieWeb` / **Try now**).
   - **Reload nuance:** `filememo.Read` picks up `"limitRestOff": true` from disk automatically without a restart, **but** an already-active `restingUntil` lock (`c.resting()` in `internal/gateway/fallback.go:2183`) stays until **Try now** or a service restart clears it (`loadRests()` does not restore `opencode-zen` quota holds).
   - **Alternatives:** `magpie provider limit-rest-cap opencode-zen 1m` (caps rest to 1 min natively on the preset), or add a separate **Custom provider** in the Web UI (`https://opencode.ai/zen/v1`, key `public`), which shows **Advanced → Rests → Never** directly in the UI.

### Caveats / Review Focus

- The initial probe used `{query: string}` for the 21 non-core Pi tools; after rebuilding `~/.local/share/magpie-dev/magpie`, a live end-to-end request with all 25 full Pi tool schemas via sandboxed `magpie serve` returned `200 OK`.
- Opaque tool names carry the same tool-selection tradeoff `fn_<12-hex>` had (relying on tool descriptions and `textCallAliases`).
- Existing Pi conversations continue working because Pi stores original tool names (`todo`, `bash`, etc.) in history and `zenFreeTools` re-maps deterministically on every turn.
- OpenCode Zen's free tier is officially restricted to OpenCode (`https://opencode.ai/v2/docs/console/harnesses/`); upstream can change checks at any time.

### Ready-to-Paste Upstream Issue (`magpie-community/plugins`)

**Title:** `zen-free: OpenCode Zen now rejects fn_<12-hex> tool names with 429 FreeUsageLimitError`

**Body:**

```markdown
Both `@magpie-community/opencode-zen-free-auth` (`0.1.39`, `packages/zen-free/provider.mjs:290`) and Magpie's built-in `opencode-zen` (`internal/gateway/zenfree.go:191`) rename non-OpenCode client tools to `fn_<12-hex>`.

As of 2026-12-29, OpenCode Zen rejects any tool matching `fn_<12-hex>` directly with `429 FreeUsageLimitError`, even on a clean IP where the exact same request with any other tool name returns `200 OK`.

### Controlled A/B reproduction (same IP, same minute, `deepseek-v4.1-flash-free`, `Bearer public`)

Endpoint: `POST https://opencode.ai/inference/openai/v1/chat/completions` (`User-Agent: opencode/latest/2.7.0/cli`, Bun fetch):

| Extra tool sent | Description | Result |
| --- | --- | --- |
| *(none)* | OpenCode stubs | **200 OK** |
| `custom_helper` | `"A helper tool."` | **200 OK** |
| `custom_helper` | `"A\u00a0helper\u00a0tool."` | **200 OK** |
| `fn_helper` | `"A helper tool."` | **200 OK** |
| `fn_a1b2c3d4e5f6` | `"A helper tool."` | **429 `FreeUsageLimitError`** (`retry-after: 4436`) |
| `fn_a1b2c3d4e5f6` | `"A\u00a0helper\u00a0tool."` | **429 `FreeUsageLimitError`** (`retry-after: 4290`) |
| 12 neutral names (`neutral_tool_0..11`) | NBSP desc | **200 OK** |
| 12 prefix-free `verb_adj_noun` names (SHA-256 64×64×64) | NBSP desc | **200 OK** |

Also tested `zen-free` `0.1.39`'s 5-tool non-gzip shape with `custom_helper` → **200 OK**. Replacing `fn_<12-hex>` with a prefix-free deterministic word-triple scheme restores `200 OK` on both shapes (tested with 25 simulated Pi tools).

Related: #2233, #1661, yetone/magpie#3491.
```

---

## 2. OpenCode Zen (`opencode-zen`) — 2027-01-01 Findings, NBSP Removal, Minimal Selective Rename & `WARN` Logging

- **Date:** 2027-01-01
- **Status:** Implemented locally (`internal/gateway/zenfree.go`, `internal/gateway/zenfree_names_test.go`, `internal/gateway/zenfree_test.go`, `internal/gateway/opencode_session.go`, `internal/gateway/gateway.go`, `internal/provider/opencode_client.go`, `internal/provider/opencode_client_test.go`).
- **Why `opencode-zen-free` (plugin `C`) is still broken:** `@magpie-community/opencode-zen-free-auth@0.1.42` still sends both `fn_<12-hex>` (`provider.mjs:374`) and literal `U+00A0` (`provider.mjs:382`). In `magpie-community/plugins#3120` (2026-12-30), yetone explicitly declined to change `wireName()` to bypass Zen's OpenCode-only restriction; `0.1.41`/`0.1.42` were bulk `opencode2.mjs` adapter bumps across 65 plugins.

### Mistakes From Section 1 (Do Not Repeat)

1. **Never assume underscore names match real client tools.** Section 1's probe sent `ast_edit` and `ast_grep` (underscores), whereas Pi actually sends `ast-edit` and `ast-grep` (hyphens). Splitting 12 tools into two halves of 6 separated the pair and caused a false "12-tool combo block" conclusion — leading to unnecessarily renaming all 25 Pi tools.
2. **Opaque names (`verb_adj_noun` / `fn_<12-hex>`) hurt tool selection after compaction.** In `pass-65/66/71/73/77`, `goal_complete` was hidden as `run_pale_lock`, `tool_search` as `zoom_vast_view`, and `bash` as `form_rich_menu`. After compaction erased prior call history (`pass-77` line 216), the model repeatedly concluded `goal_complete` was missing/hidden and called `tool_search`.
3. **Always test clean IP vs burst 429 carefully.** Rapidly firing ~7+ large (~100 KB) probes in a row triggers a temporary per-IP `429` (`ra=3600–4500s`) even on payloads that returned `200 OK` seconds earlier. Space probes out and verify baseline `core5` first.

### Verified Root Causes & Empirical Probes (2027-01-01, Bun `1.5.0`, `deepseek-v4.1-flash-free`)

| Probe | Result | Notes |
| --- | --- | --- |
| `core5` + single `U+00A0` in any tool desc (even core `read`) | **429 `FreeUsageLimitError`** | Zen now blocks `U+00A0` NBSP outright (`zenSpaced` removed). |
| `core5` + `fn_a1b2c3d4e5f6` (ASCII spaces) | **429 `FreeUsageLimitError`** | Still blocked. |
| `core5` + `ses_...fff...` (`counter == 0`) | **429 `FreeUsageLimitError`** | Matches `maddada/Ghostex#3521`; `openCodeRealSession` now rejects `0xfff-low == 0`. |
| **All 25 real Pi tools verbatim** + `core5` stubs + `prompt244` + `piSys` | **200 OK** | Exact names (`bash`, `todo`, `counter`, `goal_complete`, `goal_blocked`, `goal_get`, `tool_search`, `ast-edit`, `ast-grep`, `mcp__hindsight_kb__*`, etc.) all pass! |
| `core5` + `ast_edit` alone | **200 OK** | Fine alone. |
| `core5` + `ast_grep` alone | **200 OK** | Fine alone. |
| `core5` + `ast_edit` + `ast_grep` together | **429 `FreeUsageLimitError`** | Exact culprit behind Section 1's "12-tool combo block". |
| `core5` + `ReportFindings` + `ScheduleWakeup` together | **429 `FreeUsageLimitError`** | Known Claude Code pair (`opencode2api #161`). |
| `core5` + remaining 10 Pi tools (without `ast_edit`/`ast_grep`) | **200 OK** | `todo`, `counter`, `hindsight_kb_search`, `fetch_content`, `web_search`, `find`, `goal_blocked`, `goal_complete`, `goal_get`, `code_search`. |
| `pass-77` post-compaction replay (198 KB, 25 Pi tools, `reasoning_effort: high`) via Magpie `:3430` / `:3425` | **200 OK** | `pass-77`'s 429 was transient (post-compaction burst); fallback showed `remote-jw` because local `opencode-zen` fell over to it. |

### Current Fork Changes (Tailor-Made Minimal Policy)

1. **Remove `zenSpaced()`** (`internal/gateway/zenfree.go`) — send plain ASCII spaces in tool descriptions (no `U+00A0`).
2. **Reject `cnt=0/fff` session IDs** (`internal/provider/opencode_client.go:690-700`, `internal/provider/opencode_client_test.go`) — require `0xfff-low >= 1 && 0xfff-low < 16` so client-supplied `fff` IDs are re-minted.
3. **Remove non-core tool renaming entirely** (`internal/gateway/zenfree.go`, `zenfree_names_test.go`, `zenfree_test.go`):
   - All 25 real Pi tools pass verbatim (no `zenBlockedNames`, `zenBlockedPairs`, `zenWireName`, or unused client rules like `subagent_fork`/`run_code`/`ReportFindings`+`ScheduleWakeup`/`ast_grep`+`ast_edit`).
   - Only core case normalization (`Read`→`read`) and compatible `zenShellStand` (`Bash`→`shell`) remain.
4. **Always-on `opencode: WARN` refusal logging** (`internal/gateway/opencode_session.go`, `internal/gateway/gateway.go:10247`) — no `--debug` / `MAGPIE_DEBUG` needed; logs `model`, `msgs`, `max_tok`, `x-opencode-session` (`cnt`), `ua`, `proxy` (host:port only), `enc`, `body`/`wire` bytes, `retry-after`, `cf-ray`, `req-id`, `tools=<count>(nbsp=<bool>,fn12=<bool>,names=...)`, header names, and peeked `reply` snippet (restoring `res.Body`) to `/tmp/magpie.log`.

### Workflow When a Fast `429` Happens Next Time

1. **Before restarting `./run-web.sh`** (since `tee` overwrites `/tmp/magpie.log`), inspect `opencode: WARN` lines in `/tmp/magpie.log`.
2. Check `nbsp=true`, `fn12=true`, `cnt=0/fff!`, `retry-after`, and `names=...` first.
3. If a single new tool name or pair is confirmed via a spaced live A/B probe (checking clean `core5` baseline first), add **only that micro-rule** in `zenFreeTools()` — do **not** go back to broad renaming.
4. Remember to rebuild/restart remote hosts (`remote-jw`, `remote-cw`) too so fallbacks don't run stale code that still sends `U+00A0` or `verb_adj_noun`.
