package hostpoller

import (
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// A missing proof is named once per episode (cli#3783): the first line, then
// only a change. p.unproven holds what was last said, under "" for the host's
// own proofs and under a worker id for that worker's. It is read and written
// only by the one relaunch job (relaunchMu).

// logHostUnproven is a pass that could not prove something about the host
// itself. It ends every worker's episode: after the outage each is named anew.
func (p *Poller) logHostUnproven(code string) {
	if p.unproven[""] == code {
		return
	}
	p.unproven = map[string]string{"": code}
	p.log("relaunch-unproven", "", "worker.relaunch", "skipped", code)
}

// hostProven ends the host's episode.
func (p *Poller) hostProven() { delete(p.unproven, "") }

// sayUnproven reports whether this worker's missing proof is news: a code, or
// a session, that was not the last one said for it.
func (p *Poller) sayUnproven(workerID, sessionID, code string) bool {
	said := code + " " + sessionID
	if p.unproven[workerID] == said {
		return false
	}
	if p.unproven == nil {
		p.unproven = map[string]string{}
	}
	p.unproven[workerID] = said
	return true
}

// workerProven ends one worker's episode.
func (p *Poller) workerProven(workerID string) { delete(p.unproven, workerID) }

func isUnproven(code string) bool { return strings.HasPrefix(code, hostrelaunch.Unproven) }

// skipKind is the event kind of a skipped row: a definite mismatch with the config (cli#4425) is not a missing proof.
func skipKind(code string) string {
	if isUnproven(code) {
		return "relaunch-unproven"
	}
	return "relaunch-mismatch"
}

// skipDetail is the one-line reason an event carries for a skip code.
func skipDetail(code string) string {
	switch code {
	case hostrelaunch.FamilyMismatch:
		return "the desired state's model family is not the family this host's config gives the worker"
	case hostrelaunch.WorktreeMismatch:
		return "the desired state's worktree is not one this host's config gives the worker"
	case hostrelaunch.NotConfigured:
		return "this host's config has no entry for the worker"
	}
	return "the worker's worktree could not be resolved on this host"
}
