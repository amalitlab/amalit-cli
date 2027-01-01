package orcaterm

import (
	"time"
)

// cli#4578 part 3: the narrow reading `team session reset-context` makes, and nothing else does.
//
// A reset the agent asked for itself asks one thing of the screen before it types: may what is in this terminal be
// thrown away? So it reads the terminal, the agent and the PROMPT BOX, and refuses when a person may have typed
// something or a dialog is open. It does not ask the question `Classify` asks for a delivery ("is the turn over?"):
// what is drawn ABOVE the box (tips, banners, tool output, a notice, a waiting-for-agent row) says nothing about
// whether the box holds a draft, and it was that list of known shapes that refused a reset with nobody typing
// (cli#1155, #1856, #3769, #3863, #3880, #4566; Bo and Hugo on 2026-12-27).
//
// What still refuses, each pinned by a captured or typed screen in the tests: text in the box (a draft, our own
// leftover, a queued hint WITH text beside it), a menu, question or dialog, plan mode, a row BELOW the box that is not
// a known footer or notice (the composer is then unread), a terminal that is not an agent or cannot be read, a usage
// limit that stands, and two agents' chrome at once. The multiple-terminals rule is the caller's (it needs Orca's list).
//
// What it no longer refuses: any row above the box, whatever its shape, and Claude Code's queued-message hint ALONE
// in the box (recognised by its drawn shape, below). Every other caller keeps `Classify` and `ReadComposer`.

// ResetReading is the answer: ResetReady, or the reason the terminal may not be typed into.
type ResetReading string

const (
	ResetReady        ResetReading = "ready"
	ResetDraft        ResetReading = "draft"
	ResetMenu         ResetReading = "menu_or_question"
	ResetPlanMode     ResetReading = "plan_mode"
	ResetUnrecognized ResetReading = "unrecognized"
	ResetNoAgent      ResetReading = "no_agent"
	ResetBareShell    ResetReading = "bare_shell"
	ResetNoScreen     ResetReading = "no_screen"
	ResetRateLimited  ResetReading = "rate_limited"
)

// ReadForReset reads terminal t showing sc for a self-requested reset. family is the agent the screen and Orca agree
// on ("" when they do not, or when none shows). It reads codes only, never screen text.
func ReadForReset(t Terminal, sc *Screen, now time.Time) (family string, r ResetReading) {
	if !t.Connected {
		return "", ResetNoAgent
	}
	if sc != nil && sc.Source == SourceScreenUnavailable {
		return "", ResetNoScreen
	}
	if !t.Writable || !sc.usable() {
		return "", ResetUnrecognized
	}
	if limited, _, _ := usageLimit(sc.Tail, now); limited {
		return ScreenAgentFamily(sc), ResetRateLimited
	}
	if c, x := screenFamilies(sc); c && x {
		return "", ResetUnrecognized
	}
	shown, id := ScreenAgentFamily(sc), t.Identity()
	if shown == "" && id == "" {
		if endsInShellPrompt(sc.Tail) {
			return "", ResetBareShell
		}
		return "", ResetUnrecognized
	}
	family = shown
	if family == "" {
		family = id
	}
	if id != "" && shown != "" && id != shown {
		return "", ResetUnrecognized
	}
	switch family {
	case "claude", "codex":
	default:
		return family, ResetUnrecognized
	}
	// Plan mode is held by name, whatever the box holds: a reset is not typed over it.
	if InPlanMode(sc, family) {
		return family, ResetPlanMode
	}
	// The box. A queued-message hint alone in it is not a draft (the issue's first false refusal); the same hint with
	// text beside it is, and so is every other box that holds text.
	state, _ := ReadComposerAt(sc, family, now)
	if state == ComposerDraft && queuedHintAlone(sc, family) {
		state = ComposerEmpty
	}
	// Orca's identity alone is not a screen that draws the agent: only a dialog, which hides the chrome, may stand on it.
	if shown == "" && state != ComposerQuestion {
		return family, ResetUnrecognized
	}
	switch state {
	case ComposerEmpty:
		return family, ResetReady
	case ComposerQuestion:
		return family, ResetMenu
	case ComposerOwn, ComposerDraft:
		return family, ResetDraft
	}
	return family, ResetUnrecognized
}

// queuedHintAlone reports that Claude Code's queued-message hint is the ONLY thing the composer shows. Judged on
// the box as drawn, so typed text can never hide behind it: the screen's own draft must be the hint and nothing else,
// AND the box rows of the tail must show no text, or exactly the hint (older builds drew it in the box). A draft with
// anything more, in either place, is a person's text.
func queuedHintAlone(sc *Screen, family string) bool {
	if family != "claude" || !sc.usable() {
		return false
	}
	want := Normalize(claudeQueuedHint)
	if sc.Draft != "" && Normalize(sc.Draft) != want {
		return false
	}
	text, ok := typedText(sc.Tail, family)
	if ok && Normalize(text) != want {
		return false
	}
	// Something has to be the hint: an empty draft and an empty box is plain ComposerEmpty, never reached here.
	return Normalize(sc.Draft) == want || (ok && Normalize(text) == want)
}
