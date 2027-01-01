package orcaterm

// What a rendered Orca screen positively proves about the agent behind it.
// Every classifier holds on anything it does not recognize: an unknown shape
// is missing evidence, never quiet. Copied from internal/teamrouter's
// screen.go with the regexes kept 1:1 to router.ts at hadron-server
// b8384631, then corrected: the #1968/#1976/#1983/#1985 recap and notice
// rules (final merged form), reason codes instead of screen lines, and the
// R2 composer verdict.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// jsSpace is JavaScript's `\s` class: Go's `\s` is ASCII-only, and both
// agents draw NBSP (Claude's `❯`+U+00A0, Codex's prompt).
const jsSpace = `[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`

var (
	jsSpaceRun = regexp.MustCompile(jsSpace + `+`)
	// A column-0 rule: Claude Code's composer box is the region between the
	// last two of these, or under a titled top (titledTop). A typed rule is
	// indented, so it never matches.
	ruleLine = regexp.MustCompile(`^─{3,}` + jsSpace + `*$`)
	// titledRule is the composer's TOP border carrying the session title
	// (cli#3762), in the two shapes captured: the title filling the line after
	// one space, or the rule with the title at its right end. It is never a
	// border on its own: see titledTop.
	titledRule = regexp.MustCompile(`^(?:─{3,} | )[^\s─].* ─+` + jsSpace + `*$`)
	bareClaude = regexp.MustCompile(`^❯` + jsSpace + `*$`)
	// claudeTryHint is the composer line of a Claude Code session that has had
	// no prompt yet: a dim example, `❯ Try "fix lint errors"` (cli#3852). Orca
	// keeps dim text in the tail and reports no draft for it, while typed text
	// is blanked from the tail and reported as the draft.
	claudeTryHint = regexp.MustCompile(`^❯` + jsSpace + `Try "[^"]+"` + jsSpace + `*$`)
	leadSpace     = regexp.MustCompile(`^` + jsSpace + `*`)
)

// squash collapses whitespace (NBSP included) to single spaces and trims.
func squash(s string) string {
	return strings.TrimSpace(jsSpaceRun.ReplaceAllString(s, " "))
}

// Normalize removes every whitespace character, so a composer's wrapped
// rendering compares equal to the one-line text that was typed.
func Normalize(s string) string { return jsSpaceRun.ReplaceAllString(s, "") }

func indent(s string) int { return len([]rune(leadSpace.FindString(s))) }

// codexEmptyPrompt is the placeholder of an idle Codex composer.
const codexEmptyPrompt = "Ask Codex to do anything"

// codexPlaceholders is what an idle, EMPTY Codex composer shows.
var codexPlaceholders = map[string]bool{codexEmptyPrompt: true}

// claudeModeFooter is the ONE line Claude Code draws under an empty
// composer's box: its permission-mode line. The router required the
// "· ← for agents" suffix, but on 2.1.303 that shows only on the first screen
// after start (scratch captures, cli#907), and live workers' footers carry
// it or not, and other " · " segments such as a "PR #435" badge (a read of
// the fleet on 2026-10-18). So any trailing segments are allowed. The mode
// text varies ("bypass permissions on", "auto mode on"). With a background
// shell running the line drops the "(shift+tab to cycle)" hint ("⏵⏵ bypass
// permissions on · 1 shell", cli#1155), so the hint is optional and the mode
// text must still end in " on". Manual mode draws its own line, `⏸ manual
// mode on`, with the same trailing segments and no hint (cli#3863); no other
// `⏸` mode is accepted. If Claude Code reshapes the line, every Claude worker
// holds: fail closed.
var claudeModeFooter = regexp.MustCompile(`^(?:⏵⏵ [^·\s][^·]* on(?: \(shift\+tab to cycle\))?|⏸ manual mode on)(?: · .+)?$`)

// claudePlanFooter is plan mode's line (cli#3880). It is apart from
// claudeModeFooter on purpose: a composer over it is never proven empty, so
// nothing is typed into a plan-mode session. It only names the hold, so it
// also takes a known notice drawn beside it on the same row: unrecognized,
// that row let `team push` clear a draft (cli#3890 review).
var claudePlanFooter = regexp.MustCompile(`^⏸ plan mode on(?: \(shift\+tab to cycle\))?(?: (?:` + claudeNotices + `))?(?: · .+)?$`)

// InPlanMode reports a Claude composer box whose mode line is plan mode's,
// with nothing under the box but that one line and known notices. What the box
// holds is not judged: in plan mode neither a draft nor our own leftover may
// be typed over, submitted or cleared.
func InPlanMode(sc *Screen, family string) bool {
	if family != "claude" || !sc.usable() {
		return false
	}
	_, closing, ok := claudeBox(sc.Tail)
	if !ok {
		return false
	}
	footers := 0
	for _, l := range sc.Tail[closing+1:] {
		switch s := squash(l); {
		case s == "":
		case claudePlanFooter.MatchString(s):
			footers++
		case !claudeBelowNotice.MatchString(s):
			return false
		}
	}
	return footers == 1
}

// claudeBelowNotice is the transient one-line notices Claude Code draws under
// an empty composer, next to or in place of the mode footer: the post-update
// banner and the context-saving hint (cli#1856, seen live on alive agents),
// and the model-switch line (cli#3769). They are closed shapes, so any other
// line below the box still fails the composer read.
var claudeBelowNotice = regexp.MustCompile(`^(?:` + claudeNotices + `)$`)

const claudeNotices = `✔ Update installed · (?:Restart to update|/restart to apply)` +
	`|new task\? /clear to save \d+(?:\.\d)?[km] tokens` +
	`|⚠ switched to (?:Fable|Opus|Sonnet|Haiku) \d+(?:\.\d+)? after a flagged message · /model`

// claudeFooterWithNotice is the one combined row captured (cli#3769): the mode
// footer with the update banner right-aligned on the same row. It is judged on
// the line as drawn, not squashed: the two columns are at least two spaces
// apart, and only the captured modes and banner wording count.
var claudeFooterWithNotice = regexp.MustCompile(`^` + jsSpace + `*⏵⏵ (?:bypass permissions|auto mode) on \(shift\+tab to cycle\)` +
	jsSpace + `{2,}✔ Update installed · /restart to apply` + jsSpace + `*$`)

// isClaudeFooterRow is the mode footer as it may sit UNDER the box, alone or
// with the banner beside it. l is the line as drawn.
func isClaudeFooterRow(l string) bool {
	return claudeModeFooter.MatchString(squash(l)) || claudeFooterWithNotice.MatchString(l)
}

// UnmatchedLine names, for a LOCAL detail, the screen line that kept an empty
// Claude composer from reading idle: the first line under the box that is
// neither the mode footer nor a known notice, else the last line above the box
// that the idle read could not place. "" when nothing specific stands out. The
// text is screen content: it must never be marshalled or logged off-host.
func UnmatchedLine(lines []string, family string) string {
	_, line := unmatchedIndex(lines, family)
	return line
}

// unmatchedIndex is the index in lines of the line UnmatchedLine names, and its clipped text; (-1, "") when none stands out.
// Under the box it is the first line that is neither the footer nor a notice. Above the box it is the line idleProof judged: the
// last non-blank line of its window, so a text that appears twice there is the lower one (the one idleProof chose).
func unmatchedIndex(lines []string, family string) (int, string) {
	if family == "claude" {
		if rules := ruleIndexes(lines); len(rules) >= 2 {
			for i := rules[len(rules)-1] + 1; i < len(lines); i++ {
				if s := squash(lines[i]); s != "" && !isClaudeFooterRow(lines[i]) && !claudeBelowNotice.MatchString(s) {
					return i, clip(s)
				}
			}
		}
	}
	if _, reason, line := idleProof(lines, family); reason == "unrecognized-chrome" {
		// idleProof looked at the lines above the composer (the prompt line's box, or Codex's prompt): the lowest one with this text.
		top := len(lines)
		if family == "claude" {
			if rules := ruleIndexes(lines); len(rules) >= 2 {
				top = rules[len(rules)-2]
			}
		} else if at := lastPromptLine(lines); at >= 0 {
			top = at
		}
		for i := top - 1; i >= max(0, top-16); i-- {
			if squash(lines[i]) == line {
				return i, clip(line)
			}
		}
		return -1, clip(line)
	}
	return -1, ""
}

// UnmatchedWhere places the line UnmatchedLine names, and says nothing of its text: a fixed code (below_composer: under the
// composer box; above_composer: anywhere else, which includes a screen with no composer box), the row counted from the bottom of
// the screen (1 is the last line), and the line's length in characters, e.g. "below_composer, row 2 from the bottom, 27
// characters" (cli#4786). "" when no line stands out. It holds no screen text; the row and the length are the only things it
// says about the line, which the gate allows (a length is a small signal about a line, not its content).
func UnmatchedWhere(lines []string, family string) string {
	at, line := unmatchedIndex(lines, family)
	if line == "" || at < 0 {
		return ""
	}
	code := "above_composer"
	if rules := ruleIndexes(lines); len(rules) >= 2 && at > rules[len(rules)-1] {
		code = "below_composer"
	}
	return fmt.Sprintf("%s, row %d from the bottom, %d characters", code, len(lines)-at, len([]rune(squash(lines[at]))))
}

func clip(s string) string {
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

// claudePrompt is the line that opens Claude Code's composer box: `❯` then a
// space or nothing. A line that only starts with `❯` is not it.
var claudePrompt = regexp.MustCompile(`^❯(?:` + jsSpace + `|$)`)

// claudeBox is Claude Code's composer box: the last two rules (see
// ruleIndexes) with
// the `❯` prompt on the line right under the first. open and closing are the
// rules' indexes; ok is false when the screen draws no such box. A transcript
// that draws this whole shape at column 0 cannot be told from the composer on
// screen text alone (cli#3465).
func claudeBox(lines []string) (open, closing int, ok bool) {
	rules := ruleIndexes(lines)
	if len(rules) < 2 {
		return 0, 0, false
	}
	open, closing = rules[len(rules)-2], rules[len(rules)-1]
	if closing <= open+1 || !claudePrompt.MatchString(lines[open+1]) {
		return 0, 0, false
	}
	return open, closing, true
}

// ruleIndexes is the lines that are box borders: every plain column-0 rule,
// and the titled top of the last box when there is one.
func ruleIndexes(lines []string) []int {
	var out []int
	for i, l := range lines {
		if ruleLine.MatchString(l) {
			out = append(out, i)
		}
	}
	if top, ok := titledTop(lines, out); ok {
		out = slices.Insert(out, len(out)-1, top)
	}
	return out
}

// titledTop finds a titled border that opens the box the last plain rule
// closes: it sits after the previous plain rule, the `❯` prompt is the line
// right under it, and it is exactly as wide as the closing rule. A titled line
// anywhere else is transcript. The width is counted in runes, so a title with
// double-width characters does not match and the screen stays held.
func titledTop(lines []string, plain []int) (int, bool) {
	if len(plain) == 0 {
		return 0, false
	}
	closing, above := plain[len(plain)-1], -1
	if len(plain) > 1 {
		above = plain[len(plain)-2]
	}
	width := ruleWidth(lines[closing])
	for i := closing - 2; i > above; i-- {
		if claudePrompt.MatchString(lines[i+1]) && titledRule.MatchString(lines[i]) && ruleWidth(lines[i]) == width {
			return i, true
		}
	}
	return 0, false
}

func ruleWidth(l string) int {
	return utf8.RuneCountInString(strings.TrimRightFunc(l, unicode.IsSpace))
}

// lastPromptLine is the index of the last column-0 `›` line, or -1.
func lastPromptLine(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "›") {
			return i
		}
	}
	return -1
}

// PromptLineIsEmpty is true only on positive proof the agent's prompt holds
// no typed text (#5473: tui-idle reports idle while a human is typing).
//   - claude: the box between the last two rules (ruleIndexes) is a bare `❯` plus
//     blank lines, and the ONE nonblank line below it is the mode footer.
//     Orca blanks a composer's text in the tail and reports it as the
//     screen's draft, so the box alone is no proof: ReadComposer judges the
//     draft first, and a Claude empty composer rests on Orca reporting none.
//   - codex: the last column-0 `›` line shows the idle placeholder and every
//     line below it is footer.
//
// Anything unrecognized is NOT empty.
func PromptLineIsEmpty(lines []string, family string) bool {
	return emptyPrompt(lines, family, bareClaude)
}

// showsTryHint reports a Claude composer that holds only the dim example hint
// (cli#3852): PromptLineIsEmpty's proof with the hint in the bare `❯`'s place,
// and no draft. Text a person typed in that shape arrives as the draft, so the
// draft check is part of the proof, never left to the caller.
func showsTryHint(sc *Screen, family string) bool {
	return family == "claude" && sc.Draft == "" && emptyPrompt(sc.Tail, family, claudeTryHint)
}

// EmptyProvable reports whether this screen would prove an empty composer once
// its typed text is gone: the same proof, with the box (Claude) or the prompt
// line (Codex) read as empty, whatever it and the draft hold now. A false means
// that clearing the composer cannot end in a send, so no key should be spent on
// it (cli#3897). It proves nothing about what the composer holds.
func EmptyProvable(sc *Screen, family string) bool {
	if !sc.usable() {
		return false
	}
	lines := slices.Clone(sc.Tail)
	switch family {
	case "claude":
		open, closing, ok := claudeBox(lines)
		if !ok {
			return false
		}
		lines[open+1] = "❯"
		clear(lines[open+2 : closing])
	case "codex":
		at := lastPromptLine(lines)
		if at < 0 {
			return false
		}
		lines[at] = "› " + codexEmptyPrompt
	}
	return PromptLineIsEmpty(lines, family)
}

// emptyPrompt is PromptLineIsEmpty with the pattern Claude's first box line
// must match.
func emptyPrompt(lines []string, family string, claudeLine *regexp.Regexp) bool {
	switch family {
	case "claude":
		rules := ruleIndexes(lines)
		if len(rules) < 2 {
			return false
		}
		closing := rules[len(rules)-1]
		box := lines[rules[len(rules)-2]+1 : closing]
		if len(box) == 0 || !claudeLine.MatchString(box[0]) {
			return false
		}
		for _, l := range box[1:] {
			if squash(l) != "" {
				return false
			}
		}
		// Every nonblank line under the box must be the mode footer (at most
		// one: two mode rows stay unrecognized) or a known notice, and there
		// must be one: a bare box proves nothing.
		seen, footers := 0, 0
		for _, l := range lines[closing+1:] {
			s := squash(l)
			if s == "" {
				continue
			}
			switch {
			case isClaudeFooterRow(l):
				footers++
			case !claudeBelowNotice.MatchString(s):
				return false
			}
			seen++
		}
		return seen > 0 && footers <= 1
	case "codex":
		at := lastPromptLine(lines)
		if at < 0 {
			return false
		}
		if !codexPlaceholders[squash(strings.TrimPrefix(lines[at], "›"))] {
			return false
		}
		return codexFooterOnly(lines[at+1:])
	}
	return false
}

// codexDefaultRow is a row Codex 0.171.0 draws on its own between the status
// row and the footer; every capture so far has it under a status row ending
// in "Main" (cli#3528). Only this exact text is footer: what draws it is not
// established (the held workers had spawned no sub-agent, and Codex's
// collaboration modes are named "Plan" and "Default"), so a sibling such as
// "[plan]" stays unrecognized until a capture shows it.
const codexDefaultRow = "[default]"

func codexFooterOnly(lines []string) bool {
	for _, l := range lines {
		s := squash(l)
		if s != "" && s != "? for shortcuts" && s != codexDefaultRow && !strings.Contains(s, " · ") {
			return false
		}
	}
	return true
}

// Composer is the verdict on the composer: may it be typed into? The
// non-empty values are S5's hold reasons (hadron-server#2021) where one
// applies.
type Composer string

const (
	// ComposerEmpty: positively proven empty. The only state typed into.
	ComposerEmpty Composer = "empty"
	// ComposerOwn: it holds text that starts with our prefix, our own
	// leftover from an earlier send. The caller decides recovery.
	ComposerOwn Composer = "own-leftover"
	// ComposerDraft: it holds anything else, a human's text included. R2:
	// held, never cleared, never stored.
	ComposerDraft Composer = "draft"
	// ComposerQuestion: a question, menu or approval prompt has the screen.
	ComposerQuestion Composer = "question"
	// ComposerUnknown: no recognized composer at all, a shell included.
	ComposerUnknown Composer = "screen-unknown"
)

// questionLine recognizes a question, menu or approval prompt's own lines: a
// numbered option under a selection cursor, and the dialogs' questions.
// PROVISIONAL (cli#907): written from the agents' documented dialogs, owed
// verbatim captures from a scratch terminal before APPROVE. It is consulted
// only when the composer is not proven empty, so a false match costs a hold
// reason's name, never a send.
var questionLine = []*regexp.Regexp{
	regexp.MustCompile(`^[❯›>]` + jsSpace + `*\d+\.` + jsSpace),
	regexp.MustCompile(`(?i)^do you want to `),
	regexp.MustCompile(`(?i)^would you like to `),
	regexp.MustCompile(`(?i)^allow (this|command|the following)`),
	regexp.MustCompile(`(?i)^(approve|press enter to confirm|esc to cancel)`),
}

func isQuestion(lines []string) bool {
	for _, l := range lines[max(0, len(lines)-16):] {
		s := squash(l)
		for _, re := range questionLine {
			if re.MatchString(s) {
				return true
			}
		}
	}
	return false
}

// claudeQueuedHint is what Claude Code 2.1.348 draws in the prompt box for a message queued behind the running turn
// (cli#3976): the queued text is not shown, only this hint.
const claudeQueuedHint = "Press up to edit queued messages"

// ShowsQueuedHint reports that the composer holds nothing but Claude Code's queued-message hint: its whole text, in the
// box or as the screen's draft, is the hint and nothing more. A queued message is a person's text waiting to go, so
// ReadComposer holds it like a draft and a worker's self-reset refuses over it (cli#3974); this names that reading so it
// is on purpose and a test notices a change to it (cli#3976). Typed text that only mentions or follows the hint is not
// it: that is an ordinary draft. Only Claude's box is read for it; no other agent is known to draw it.
func ShowsQueuedHint(sc *Screen, family string) bool {
	if family != "claude" || !sc.usable() {
		return false
	}
	want := Normalize(claudeQueuedHint)
	if sc.Draft != "" {
		return Normalize(sc.Draft) == want
	}
	text, ok := typedText(sc.Tail, family)
	return ok && Normalize(text) == want
}

// ReadComposer judges the composer under R2. leftover is the composer's own
// text, returned only with ComposerOwn so the caller can compare it with
// what it is about to send; it must never be logged or reported. Text that
// opens with any of ownPrefixes is the deliverer's own.
//
// Order matters. A draft is judged first and for BOTH families: the router
// let a Claude screen that proves the composer empty refute Orca's draft
// (#6736), and R2 inverts that. Any draft that is not ours holds, so a ghost
// draft now reaches a human through S5's stuck alarm instead of being typed
// over.
func ReadComposer(sc *Screen, family string, ownPrefixes ...string) (state Composer, leftover string) {
	if !sc.usable() {
		return ComposerUnknown, ""
	}
	// A queued message holds like a draft, on purpose (cli#3976): judged first, so no later rule can read the hint as an
	// empty box or as the deliverer's own text. The answer is the one the generic draft rule below would give.
	if ShowsQueuedHint(sc, family) {
		return ComposerDraft, ""
	}
	if sc.Draft != "" {
		if ownText(sc.Draft, ownPrefixes) {
			return ComposerOwn, sc.Draft
		}
		return ComposerDraft, ""
	}
	if PromptLineIsEmpty(sc.Tail, family) || showsTryHint(sc, family) {
		return ComposerEmpty, ""
	}
	if isQuestion(sc.Tail) {
		return ComposerQuestion, ""
	}
	text, ok := typedText(sc.Tail, family)
	if !ok {
		return ComposerUnknown, ""
	}
	if ownText(text, ownPrefixes) {
		return ComposerOwn, text
	}
	return ComposerDraft, ""
}

// ownText: text opens with one of the deliverer's own prefixes.
func ownText(text string, prefixes []string) bool {
	t := Normalize(text)
	for _, p := range prefixes {
		if p := Normalize(p); p != "" && strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// typedText is what a recognized composer shows typed into it: Claude's box
// (the `❯` line plus its continuation lines, between the last two rules,
// with the hint line below gone), or Codex's last `›` line with footer only
// below it. ok is false when no composer is recognized.
func typedText(lines []string, family string) (string, bool) {
	switch family {
	case "claude":
		open, closing, ok := claudeBox(lines)
		if !ok {
			return "", false
		}
		box := lines[open+1 : closing]
		parts := []string{strings.TrimPrefix(box[0], "❯")}
		parts = append(parts, box[1:]...)
		text := squash(strings.Join(parts, " "))
		return text, text != ""
	case "codex":
		at := lastPromptLine(lines)
		if at < 0 || !codexFooterOnly(lines[at+1:]) {
			return "", false
		}
		text := squash(strings.TrimPrefix(lines[at], "›"))
		if text == "" || codexPlaceholders[text] {
			return "", false
		}
		return text, true
	}
	return "", false
}

// Liveness is what the window above the prompt proves.
type Liveness string

const (
	Busy    Liveness = "busy"
	Idle    Liveness = "idle"
	Unknown Liveness = "unknown"
)

var (
	// spinnerClock (cli#4196): the elapsed timer a running spinner draws inside
	// its parenthesis, units attached to their digits and the whole token
	// delimited: "(12s · …)", "(5m 55s · ↓ 15.6k tokens)", "(1h 2m 3s)",
	// "(12.5s)", "(2 agents · 12s)". The parenthesis still opens on a digit, as
	// it always did (a row such as "(running a hook · 0s)" stays unrecognized,
	// pinned by the manual-mode fixtures), but the timer may follow other
	// tokens when a spinner separator (· or •) sits between them: a digit-led
	// token followed by a separator, then the timer ("(2 agents · 12s)"), is
	// still running; "(31 passed in 1.2s)" has no separator and is prose. Prose
	// that merely holds a "(" + digit and a digit + "s" somewhere
	// ("(31 passed, 1 skipped)", "(1472 s)") is not a timer. A parenthesis
	// that really holds a timer-shaped token in prose ("(30s timeout)") still
	// reads as running: the failure we accept is busy, never idle.
	spinnerClock = regexp.MustCompile(`[（(](?:\d[^()（）]*?[·•]\s*)?(?:\d+h\s*)?(?:\d+m\s*)?\d+(?:\.\d+)?s\b`)
	// spinnerDone: "done" as a word (cli#4228), so "abandoned" or "undone" in a
	// running row does not read as a finished turn. A whole-word "done" inside
	// a running row ("Bash(npm run done)") still does: the failure we accept is
	// the unknown reading, never a typed-into working agent.
	spinnerDone   = regexp.MustCompile(`(?i)\bdone\b`)
	spinnerWorked = regexp.MustCompile(`(?i)worked for`)
	callingTool   = regexp.MustCompile(`(?i)^calling [a-z]`)
	// claudeThinking: Claude's working line before its timer appears, a
	// spinner glyph and a verb ending in an ellipsis ("✢ Noodling…"). A
	// completed turn's line ("✻ Crunched for 2s") has no ellipsis.
	claudeThinking = regexp.MustCompile(`^[✢✳✶✻✽∗*·] \p{L}+…$`)
)

// spinnerTimer is a parenthesized elapsed timer: a running spinner.
func spinnerTimer(s string) bool {
	return spinnerClock.MatchString(s) && !spinnerDone.MatchString(s) && !spinnerWorked.MatchString(s)
}

// idleMarkers POSITIVELY prove the agent is not working: a completed turn,
// a fresh launch's chrome, or (#1983) the content-suppression notice header,
// which is a suppressed turn's only completion evidence (it draws no
// footer). Its BODY lines are never markers (noticeBody).
var idleMarkers = []*regexp.Regexp{
	regexp.MustCompile(`· done`), regexp.MustCompile(`^⏺ Done`), regexp.MustCompile(`^Done\.`),
	regexp.MustCompile(`^✻ \w+ for \d+[ms]`), regexp.MustCompile(`^✻ Compacted while idle`),
	// cli#2126: the same banner drawn with ●. ● also starts Claude's ordinary
	// output lines, so only the whole sentence at the start counts.
	regexp.MustCompile(`^● Compacted while idle, before the prompt cache expired`),
	regexp.MustCompile(`/clear to save`), regexp.MustCompile(`^new task\? /clear`), regexp.MustCompile(`recap:`), regexp.MustCompile(`Share Claude Code`),
	regexp.MustCompile(`Claude Code v\d`), regexp.MustCompile(`glm-[\d.]`),
	regexp.MustCompile(`OpenAI Codex \(v`), regexp.MustCompile(`Update available!`), regexp.MustCompile(`Worked for `),
	regexp.MustCompile(`ⓘ This content can’t be shown`),
}

var (
	weakEcho      = regexp.MustCompile(`^❯ `)
	weakBanner    = regexp.MustCompile(`^[▐▛█▝▜▀│╭╮╰╯ ]*[~❯]`)
	weakPerms     = regexp.MustCompile(`^permissions: `)
	weakCollapsed = regexp.MustCompile(`^\+ (Show details|\d+ lines)`)
	// Claude Code 2.1.303 (scratch captures, cli#906): the logo's model
	// line, the launch's update notice, and the effort indicator drawn
	// right-aligned above the box. A logo line that carries the version is
	// the banner marker itself, so it is never weak.
	weakLogo = regexp.MustCompile(`^[▐▛█▝▜▀]{2,}`)
	// cli#4566: the update banner ("✔ Update installed · /restart to apply") says nothing about a turn, so it is chrome that
	// is skipped to reach the row that does, never evidence itself: behind a blank row over a "Waiting for … background agent"
	// row it used to be the row judged, and read idle.
	weakUpdate = regexp.MustCompile(`^Updated to latest\. |changelog for details$|^[✔✓] Update installed`)
	weakEffort = regexp.MustCompile(`^[◐◑◒◓○●] \w+ · /effort$`)
)

// claudeSurvey is Claude Code's optional session survey, drawn above an empty
// composer after a turn: a question line and its answer row (cli#3759). Exact
// closed shapes, weak chrome only: the survey is never proof of anything, and
// the completed turn above it must still be the evidence. A lone digit sent
// on its own answers it, but a wake written in one piece is submitted intact
// (testdata/session-survey-3759/README.md), so it does not hold a send.
var (
	claudeSurveyQuestion = regexp.MustCompile(`^● How is Claude doing this session\? \(optional\)$`)
	claudeSurveyOptions  = regexp.MustCompile(`^1: Bad 2: Fine 3: Good 0: Dismiss$`)
)

// codexWeeklyLowAllowanceNotice is Codex's low-allowance warning, drawn on the line above
// the `›` prompt once the weekly allowance runs low (cli#3767). Two closed shapes, the only
// forms observed, both weekly with a percentage: "⚠ Heads up, you have less than N% of your
// weekly limit left. Run /status for a breakdown." and, below a further threshold,
// "⚠ weekly limit: N% left · /status" (cli#3992). Only as the row directly above the `›`
// prompt: other windows or wording stay unrecognized and hold a send. Chrome only, never
// evidence, and Codex only.
var codexWeeklyLowAllowanceNotice = regexp.MustCompile(`^⚠ (?:Heads up, you have less than \d{1,3}% of your weekly limit left\. Run /status for a breakdown\.|weekly limit: \d{1,3}% left · /status)$`)

// claudeAutoCompactRow is Claude Code's context hint, drawn right-aligned on the
// row directly above the composer once the context runs low (cli#3899). Chrome
// only, never evidence: it is skipped, so the marker above it is still what has
// to prove the turn completed. One closed shape, and Claude only.
var claudeAutoCompactRow = regexp.MustCompile(`^(?:100|[1-9]?\d)% until auto-compact$`)

// The other rows Claude Code draws above an idle composer that are no part of a
// turn (cli#3947, each from a captured screen): the auto-compact notice, the
// remote-control upsell (right-aligned) and the post-update banner (also
// right-aligned). Closed shapes, chrome only, never evidence.
var (
	claudeAutoCompactNotice = regexp.MustCompile(`^∷ Auto now compacts near \d+[km] tokens · /autocompact \w+ to opt out$`)
	claudeRemoteControlHint = regexp.MustCompile(`^control this session from your phone · /remote-control$`)
	claudeUpdateBanner      = regexp.MustCompile(`^✔ Update installed · (?:Restart to update|/restart to apply)$`)
	// claudeScrolledPill: Claude Code's scrolled-up view draws "N new message
	// (ctrl+end) ↓" over the newest output row (cli#3947), so the newest turn,
	// and any completion line it ends with, is hidden.
	claudeScrolledPill = regexp.MustCompile(`\d+ new messages? \(ctrl\+end\) ↓`)
)

// isClaudeChromeAbove is a row of the chrome above the composer that proves
// nothing about the turn.
func isClaudeChromeAbove(s string) bool {
	return claudeAutoCompactRow.MatchString(s) || claudeAutoCompactNotice.MatchString(s) ||
		claudeRemoteControlHint.MatchString(s) || claudeUpdateBanner.MatchString(s)
}

// claudeSurveySkip flags the survey's two rows, and only as the ordered pair
// (question, then its answer row directly below) on a Claude screen: either row
// alone, or the pair reversed, is not the survey and is judged like any line.
func claudeSurveySkip(window []string, family string) []bool {
	skip := make([]bool, len(window))
	if family != "claude" {
		return skip
	}
	for j := 0; j+1 < len(window); j++ {
		if claudeSurveyQuestion.MatchString(window[j]) && claudeSurveyOptions.MatchString(window[j+1]) {
			skip[j], skip[j+1] = true, true
		}
	}
	return skip
}

// isWeakChrome may surround a strong marker without explaining it away; it
// never substitutes for one. #1983 adds the collapsed-output indicators.
func isWeakChrome(s string) bool {
	return weakEcho.MatchString(s) || weakBanner.MatchString(s) || weakPerms.MatchString(s) || weakCollapsed.MatchString(s) ||
		(weakLogo.MatchString(s) && !matchesAny(idleMarkers, s)) || weakUpdate.MatchString(s) || weakEffort.MatchString(s) ||
		claudeModeFooter.MatchString(s)
}

var (
	recapHeader  = regexp.MustCompile(`^(` + jsSpace + `*)(?:↳ Recap:|※ recap:)`)
	noticeHeader = regexp.MustCompile(`^(` + jsSpace + `*)ⓘ This content can’t be shown`)
	// noticeBody: the suppression notice box's body shapes, on the squashed
	// line. Never standalone evidence: they count only as contiguous members
	// of an identified notice block (#1985 round 2, Ada's #12876 ruling).
	noticeBody = []*regexp.Regexp{
		regexp.MustCompile(`^We take extra care`), regexp.MustCompile(`^authorized security work`), regexp.MustCompile(`^get broader access\.`),
		regexp.MustCompile(`^Learn more: https:`), regexp.MustCompile(`^Apply for Daybreak:`),
		regexp.MustCompile(`^https://openai\.com/form/`), regexp.MustCompile(`^openai\.com/form/`),
	}
)

// recapBlockSkip flags the lines of a completed turn's own summary chrome,
// positionally newer than the marker that proves the turn completed. The
// membership is structural (router.ts recapBlockSkip at b8384631):
//   - a recap header is skipped, and so is each following RAW line indented
//     STRICTLY deeper than it; the first line at or below its indent ends the
//     block and is judged (#1976, tightened by #1985's blind P2);
//   - a notice header is NOT skipped (it is the evidence), but the contiguous
//     notice-body shapes below it are, so the scan reaches it; any other line
//     ends the block (#12876).
//
// A deep indent with no header above it is never skipped.
func recapBlockSkip(raw []string) []bool {
	skip := make([]bool, len(raw))
	for j := range raw {
		if m := recapHeader.FindStringSubmatch(raw[j]); m != nil {
			skip[j] = true
			base := len([]rune(m[1]))
			for k := j + 1; k < len(raw); k++ {
				if indent(raw[k]) > base {
					skip[k] = true
				} else {
					break
				}
			}
			continue
		}
		if noticeHeader.MatchString(raw[j]) {
			for k := j + 1; k < len(raw); k++ {
				if !matchesAny(noticeBody, squash(raw[k])) {
					break
				}
				skip[k] = true
			}
		}
	}
	return skip
}

func matchesAny(res []*regexp.Regexp, s string) bool {
	for _, re := range res {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// IdleProof judges the window directly above the prompt chrome: Busy (a
// running-turn line), Idle (the newest line that is neither weak chrome nor
// a completed turn's recap/notice tail is a strong idle marker), or Unknown.
// The reason is a code: the line that decided is never returned.
func IdleProof(lines []string, family string) (Liveness, string) {
	live, reason, _ := idleProof(lines, family)
	return live, reason
}

// idleProof is IdleProof plus the squashed line that was judged and not
// matched, for a LOCAL detail only (cli#1856): callers that hand a reason to
// another process or a log use IdleProof, which never returns screen text.
func idleProof(lines []string, family string) (Liveness, string, string) {
	var at int
	switch family {
	case "claude":
		rules := ruleIndexes(lines)
		if len(rules) < 2 {
			return Unknown, "no-prompt-box", ""
		}
		at = rules[len(rules)-2]
	case "codex":
		at = lastPromptLine(lines)
		if at < 0 {
			return Unknown, "no-prompt-line", ""
		}
	default:
		return Unknown, "unknown-family", ""
	}
	// Depth 16 (#1968): a completed turn's summary tail must not push its
	// footer out of evidence. Busy detection does not trade for it: both
	// agents pin the running-turn line directly above the prompt.
	var raw []string
	for _, l := range lines[max(0, at-16):at] {
		if strings.TrimSpace(l) != "" {
			raw = append(raw, l)
		}
	}
	window := make([]string, len(raw))
	for i, l := range raw {
		window[i] = squash(l)
	}
	for _, l := range window {
		if runningTurn(l, family) {
			return Busy, "running-turn", ""
		}
	}
	if family == "codex" {
		if above, ok := codexSplash(lines, at); ok {
			// The art does not count against how far up a running turn is
			// looked for.
			for _, l := range above[max(0, len(above)-16):] {
				if runningTurn(squash(l), family) {
					return Busy, "running-turn", ""
				}
			}
			if isFreshCodexLaunch(above) {
				return Idle, "fresh-launch", ""
			}
		}
		if matchesCodexCollapsedTurn(lines, at) {
			return Idle, "completed-turn", ""
		}
	}
	// A scrolled-up view hides the newest turn: whatever marker sits above the
	// pill is an older turn's, so it proves nothing (cli#3947).
	if family == "claude" && slices.ContainsFunc(window, claudeScrolledPill.MatchString) {
		return Unknown, "scrolled-up", ""
	}
	skip := recapBlockSkip(raw)
	for k, v := range claudeSurveySkip(window, family) {
		skip[k] = skip[k] || v
	}
	if family == "codex" {
		for k, l := range window {
			// The window ends at the prompt row and drops blank rows, so adjacency is
			// checked on the screen's own row above the prompt. The same text
			// anywhere else is output and is judged like any line, so a duplicate,
			// an echo or a blank-separated copy cannot be stripped to expose an
			// older marker as idle proof (#3770).
			if k == len(window)-1 && codexWeeklyLowAllowanceNotice.MatchString(l) && at > 0 && codexWeeklyLowAllowanceNotice.MatchString(squash(lines[at-1])) {
				skip[k] = true
			}
		}
	}
	if family == "claude" {
		// Adjacency is checked on the screen's own rows above the composer: the
		// window drops blank rows, so the same text anywhere else is output and
		// is judged like any line (as for Codex's notice, #3770). The chrome is
		// the unbroken run of such rows right above the box, so the last
		// entries of the window.
		for j, n := at-1, len(window)-1; j >= 0 && n >= 0 && isClaudeChromeAbove(squash(lines[j])); j, n = j-1, n-1 {
			skip[n] = true
		}
	}
	if family == "claude" && claudeWaitsForAgent(window, skip) {
		return Busy, waitingForAgentReason, ""
	}
	i := len(window) - 1
	for i >= 0 && (isWeakChrome(window[i]) || skip[i]) {
		i--
	}
	if i < 0 {
		return Unknown, "no-evidence", ""
	}
	if matchesAny(idleMarkers, window[i]) {
		return Idle, "completed-turn", ""
	}
	return Unknown, "unrecognized-chrome", window[i]
}

// cli#4572: a subagent still runs while the turn that started it is over. Claude Code draws that as a row
// "✻ Waiting for N background agent(s) to finish" above the box, and, on a completion line, as " · N background agent(s)
// still running". Both say work goes on, and neither is proof of idle. Notice rows (an update notice, the /clear hint, the
// share line) and blank rows can be drawn under such a row; they are no evidence either way, so they must not be the row that
// is judged. One closed shape, at the start of the row and for subagents only (a background shell is not this).
// waitingForAgentReason is IdleProof's reason code for that hold.
const waitingForAgentReason = "waiting-for-agent"

// WaitingForAgentReason is waitingForAgentReason for a caller outside the package: a reset keeps this hold before the
// clear whatever any other source says about the turn (cli#4578, Victor's read of cor:agt:070:01).
const WaitingForAgentReason = waitingForAgentReason

var (
	claudeWaitingForAgent = regexp.MustCompile(`^[✢✳✶✻✽∗*·] Waiting for \d+ background agents? to finish\b`)
	claudeAgentsStillRun  = regexp.MustCompile(`\b[1-9]\d* background agents? still running\b`)
	// claudeTurnCompleted: a completion line, which with no running agent named ends a hold. The notices among idleMarkers
	// (/clear, Share, Update available, a recap, the logo) are not completions of a turn.
	claudeTurnCompleted = []*regexp.Regexp{
		regexp.MustCompile(`· done`), regexp.MustCompile(`^⏺ Done`), regexp.MustCompile(`^Done\.`),
		regexp.MustCompile(`^✻ \w+ for \d+[ms]`), regexp.MustCompile(`^✻ Compacted while idle`),
	}
)

// claudeNotice: the notice rows Claude Code draws among or under a transcript that say nothing about a turn: the update
// notice, the /clear hint, the share line, a recap. They neither end a hold nor are judged over it.
var claudeNotice = []*regexp.Regexp{
	regexp.MustCompile(`Update available!`), regexp.MustCompile(`/clear to save`), regexp.MustCompile(`^new task\? /clear`),
	regexp.MustCompile(`Share Claude Code`), regexp.MustCompile(`recap:`),
}

// claudeWaitsForAgent reports whether the screen holds for a running subagent: reading up from the box, every row is a
// notice (or chrome the proof skips) until the newest row that speaks of a running agent. Any other row first (an answer, a
// tool result, "Agent finished", a completion line naming no running agent) means the transcript moved on, so the hold is
// over and the screen is judged as it always was. window is squashed, blank rows dropped; skip marks its chrome rows.
func claudeWaitsForAgent(window []string, skip []bool) bool {
	for k := len(window) - 1; k >= 0; k-- {
		l := window[k]
		switch {
		case claudeWaitingForAgent.MatchString(l), claudeAgentsStillRun.MatchString(l) && matchesAny(claudeTurnCompleted, l):
			return true
		case skip[k], weakUpdate.MatchString(l), weakEffort.MatchString(l), claudeModeFooter.MatchString(l), matchesAny(claudeNotice, l):
		default:
			return false
		}
	}
	return false
}

// The screen of a Codex session that has had no prompt (cli#3864, captured on
// 0.174.0): the header row, the working directory row, 17 rows of Braille art,
// then the composer. The art alone is taller than idleProof's window, so the
// header that proves a fresh launch was never read. Both rows are matched as
// drawn, indent included, so a copy quoted deeper in output is not them.
var (
	codexSplashArt    = regexp.MustCompile(`^[\x{2800}-\x{28ff} ]*$`)
	codexSplashHeader = regexp.MustCompile(`^  >_ OpenAI Codex \(v\d+\.\d+\.\d+\)` + jsSpace + `*$`)
	codexSplashPath   = regexp.MustCompile(`^     [~/]`)
)

// codexSplash is the splash art ending at the prompt row `at`: above is what
// the screen draws over it, blank rows dropped, and ok is false when no art
// sits there.
func codexSplash(lines []string, at int) (above []string, ok bool) {
	top := at
	for top > 0 && codexSplashArt.MatchString(squash(lines[top-1])) {
		top--
		ok = ok || squash(lines[top]) != ""
	}
	for _, l := range lines[:top] {
		if squash(l) != "" {
			above = append(above, l)
		}
	}
	return above, ok
}

// isFreshCodexLaunch: the header and the working directory are all the screen
// draws above the splash.
func isFreshCodexLaunch(above []string) bool {
	return len(above) == 2 && codexSplashHeader.MatchString(above[0]) && codexSplashPath.MatchString(above[1])
}

// A Codex turn that ran a command folds its work into a header ABOVE the answer
// once it completes (cli#3881, captured on 0.174.0): the header, the answer's
// block, at most one tip row (and the allowance warning), then the composer. The newest row is then the
// answer, which is no marker. While an answer streams Codex draws no `Working`
// row and no header for that turn, so only this exact shape counts, and any
// other row holds. Rows are matched as drawn: the header and the answer's
// first row start at column 0, the rest of the answer is indented.
var (
	codexWorkHeader = regexp.MustCompile(`^▸ Worked for (<1s|(\d+h )?(\d+m )?\d+s) • \d{1,2}:\d{2}( [AP]M)?$`)
	codexTipRow     = regexp.MustCompile(`^  └ Tip: `)
)

// matchesCodexCollapsedTurn reports whether the rows around the composer at
// `at` are laid out as a completed turn in that shape. The answer may be taller
// than idleProof's window; the walk ends at its first row.
//
// The layout alone does not say the turn is the latest one. It must also see no
// prompt echo under the header, and the idle footer below the composer. Codex
// 0.174.0 adds a submitted prompt's echo in the handler that clears the
// composer, before the turn starts (input_submission.rs), so a redrawn frame
// shows it before any `Working` row.
//
// A frame not yet redrawn after a submission is the earlier idle screen, and
// looks idle to this as to every other marker. Delivery bounds what that costs:
// it types only into a composer it separately reads as empty, holds the
// composer claim from that read to the receipt, and already types into a busy
// agent, which queues the line, once the busy-delay cap passes.
func matchesCodexCollapsedTurn(lines []string, at int) bool {
	// `? for shortcuts` is the idle footer's; a running turn's says `esc to
	// interrupt` there, and a capture cut off at the composer has neither.
	// An interrupt offered anywhere below vetoes the hint beside it.
	below := lines[at+1:]
	idle := func(l string) bool { return strings.Contains(l, "? for shortcuts") }
	running := func(l string) bool { return strings.Contains(l, "to interrupt") }
	if !codexFooterOnly(below) || !slices.ContainsFunc(below, idle) || slices.ContainsFunc(below, running) {
		return false
	}
	end := at
	if end > 0 && codexWeeklyLowAllowanceNotice.MatchString(squash(lines[end-1])) {
		end--
	}
	var above []string
	for _, l := range lines[:end] {
		if l = strings.TrimRight(l, " "); l != "" {
			above = append(above, l)
		}
	}
	i := len(above) - 1
	if i >= 0 && codexTipRow.MatchString(above[i]) {
		i--
	}
	for ; i >= 0; i-- {
		if strings.HasPrefix(above[i], "• ") {
			return i > 0 && codexWorkHeader.MatchString(above[i-1])
		}
		// Indented rows continue the answer, except a tool's own rows.
		s := squash(above[i])
		if !strings.HasPrefix(above[i], "  ") || strings.HasPrefix(s, "▸ ") || strings.HasPrefix(s, "└ ") {
			return false
		}
	}
	return false
}

// runningTurn reports a squashed line that only a turn in progress draws.
func runningTurn(l, family string) bool {
	return strings.Contains(l, "to interrupt") || strings.Contains(l, "run in background") ||
		strings.Contains(l, "Working (") || callingTool.MatchString(l) || spinnerTimer(l) ||
		(family == "claude" && claudeThinking.MatchString(l))
}

// bannerChrome: banner/completion markers anchor to the START of a line,
// optionally behind banner chrome, never after arbitrary content (#1823).
const bannerChrome = `[│╭╮╰╯─▐▛█▝▜▀ >_› ]*`

var (
	claudeBanner = regexp.MustCompile(`^` + bannerChrome + `(Claude Code v\d|glm-[\d.]|/clear to save|※ recap:)`)
	codexBanner  = regexp.MustCompile(`^` + bannerChrome + `(OpenAI Codex \(v|Worked for |Ask Codex to do anything)`)
)

// ScreenAgentFamily is the agent family a rendered screen POSITIVELY shows,
// or "": a shell, or both families' chrome at once (hold, never guess).
func ScreenAgentFamily(sc *Screen) string {
	claude, codex := screenFamilies(sc)
	switch {
	case claude && !codex:
		return "claude"
	case codex && !claude:
		return "codex"
	}
	return ""
}

// screenFamilies is which families' chrome a screen shows. Both true is
// ambiguity, which callers that must tell it from "neither" read here.
func screenFamilies(sc *Screen) (claude, codex bool) {
	if !sc.usable() {
		return false, false
	}
	claude = len(ruleIndexes(sc.Tail)) >= 2
	for _, l := range sc.Tail {
		if strings.HasPrefix(l, "✻ ") || strings.HasPrefix(l, "⏺ ") || claudeBanner.MatchString(l) {
			claude = true
		}
		if (strings.HasPrefix(l, "›") && squash(strings.TrimPrefix(l, "›")) != "") ||
			strings.HasPrefix(l, "permissions: ") || codexBanner.MatchString(l) {
			codex = true
		}
	}
	return claude, codex
}

// The startup notices Claude Code draws under its logo on a fresh or just-cleared screen (cli#4576, captured on 2.1.358,
// testdata/clear-notices-4576). A closed list: a notice that is not on it keeps the reading unproven, which is the
// signal to capture it and add it, never to guess.
var (
	claudeLogoVersionRow = regexp.MustCompile(`^▐▛███▛█ +Claude Code v\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`)
	claudeStartupNotices = []*regexp.Regexp{
		regexp.MustCompile(`^✉ You've got mail · a letter from the Claude Code team · /letter to open$`),
		regexp.MustCompile(`^Dream even bigger with Opus [\d.]+ and Sonnet [\d.]+\. /model to switch$`),
		regexp.MustCompile(`^\d+ more notices? hidden \(ctrl\+o to expand\)$`),
	}
)

// freshClearNotices: the screen is a fresh Claude screen, nothing but the three-row logo block, startup notices on the
// closed list above (and blank rows), the box and what is under it. The logo's version row must be the first row drawn:
// a prompt echo, a turn, or output of any kind anywhere above the box means a conversation is there, and nothing is
// excused. It excuses rows only; the caller still requires the box empty and the footer known.
func freshClearNotices(lines []string) bool {
	rules := ruleIndexes(lines)
	if len(rules) < 2 {
		return false
	}
	at := rules[len(rules)-2]
	first := -1
	for i := 0; i < at; i++ {
		if squash(lines[i]) != "" {
			first = i
			break
		}
	}
	if first < 0 || !claudeLogoVersionRow.MatchString(squash(lines[first])) || first+2 >= at {
		return false
	}
	// The logo's model row and directory row; the directory row is the last of the block.
	if squash(lines[first+1]) == "" || squash(lines[first+2]) == "" {
		return false
	}
	notices := 0
	for _, l := range lines[first+3 : at] {
		sq := squash(l)
		if sq == "" {
			continue
		}
		if !matchesAny(claudeStartupNotices, sq) {
			return false
		}
		notices++
	}
	return notices > 0
}
