package team

// cli#4448: `pr freeze <build task> --when-green` makes "freeze once CI is green" one blocking command, so a
// builder's last action in a turn is the wait itself. CI state is read with the user's own GitHub CLI (`gh pr
// view <PR URL> --json headRefOid,state,statusCheckRollup`): one call answers the head and the checks of that
// head together. The CLI holds no GitHub credential: gh uses its own sign-in, nothing of it is read, stored or
// sent to the platform, and gh is started without the amalit environment (no AMALIT_* or HADRON_* variable,
// so the amalit token never reaches it). The platform is not told anything about GitHub; only the freeze
// (and, with --pr, the task's reference list) is written, exactly as a plain freeze and task update would.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

const (
	prWhenGreenDefaultTimeout  = 45 * time.Minute
	prWhenGreenMaxTimeout      = 24 * time.Hour
	prWhenGreenDefaultInterval = 30 * time.Second
	// A gh read that fails this many times in a row during the wait ends it (exit 7); one network blip in a
	// 45-minute wait does not.
	prWhenGreenReadAttempts = 3
	// Green must hold on this many reads in a row before the freeze: a workflow that registers its checks
	// a little after another one finished would otherwise be missed.
	prWhenGreenStableReads = 2
	prGHReadTimeout        = 60 * time.Second
)

// A GitHub pull request URL: https, a host (no port), owner, repository and number, nothing after but a
// slash. The anchored shape also keeps the value from ever reading as a gh flag.
var prPullURL = regexp.MustCompile(`^https://([A-Za-z0-9.-]+)/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*/?$`)

// prHost names the host a PR URL that matched prPullURL points at, lowercased.
func prHost(prURL string) string {
	m := prPullURL.FindStringSubmatch(prURL)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

// prHostAllowed says whether gh may be pointed at the PR's host: github.com, or the host the caller chose
// for gh with GH_HOST. The URL normally comes from task data that anyone who may update the task can set,
// and gh contacts the host named in it, attaching an enterprise token from the environment to any host other
// than github.com (#4456 SECURITY F1); so no other host is contacted at all.
func prHostAllowed(host string) bool {
	if host == "github.com" {
		return true
	}
	chosen := strings.ToLower(strings.TrimSpace(os.Getenv("GH_HOST")))
	return chosen != "" && host == chosen
}

type prWhenGreenOpts struct {
	head     string // optional: the head the caller expects; must be the PR's head at the start
	pr       string // optional: --pr
	timeout  time.Duration
	interval time.Duration
}

// prCheckDTO is one check at the head, as judged: result is pass, fail or pending.
type prCheckDTO struct {
	Name     string `json:"name"`
	Workflow string `json:"workflow"`
	Result   string `json:"result"`
}

type prWhenGreenDTO struct {
	PR       string       `json:"pr"`
	Head     string       `json:"head"`
	RefAdded bool         `json:"refAdded"`
	Checks   []prCheckDTO `json:"checks"`
}

type prFreezeGreenDTO struct {
	prReceiptDTO
	WhenGreen prWhenGreenDTO `json:"whenGreen"`
}

type prSnapshot struct {
	head   string
	state  string
	checks []prCheckDTO
}

// ghRollupItem is one statusCheckRollup entry as gh prints it: a CheckRun (name, workflowName, status,
// conclusion) or a commit StatusContext (context, state).
type ghRollupItem struct {
	Typename     string `json:"__typename"`
	Name         string `json:"name"`
	WorkflowName string `json:"workflowName"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	Context      string `json:"context"`
	State        string `json:"state"`
	StartedAt    string `json:"startedAt"`
}

// readPRWithGH runs `gh pr view` once. A failure is returned with gh's first stderr line only.
func readPRWithGH(ctx context.Context, prURL string) (prSnapshot, error) {
	ghPath, err := exec.LookPath("gh")
	if err != nil {
		return prSnapshot{}, exitcode.Newf(exitcode.Usage, "--when-green reads the PR's checks with the GitHub CLI (gh), which is not on PATH: install gh and sign in with gh auth login")
	}
	ctx, cancel := context.WithTimeout(ctx, prGHReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ghPath, "pr", "view", prURL, "--json", "headRefOid,state,statusCheckRollup")
	cmd.Env = ghEnviron(os.Environ(), prHost(prURL))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr, cmd.Stdin = &stdout, &stderr, nil
	if err := cmd.Run(); err != nil {
		line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		if line == "" {
			line = err.Error()
		}
		if len(line) > 200 {
			line = line[:200] + "…"
		}
		return prSnapshot{}, errors.New(output.SafeCell(line))
	}
	var view struct {
		HeadRefOid        string         `json:"headRefOid"`
		State             string         `json:"state"`
		StatusCheckRollup []ghRollupItem `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &view); err != nil {
		return prSnapshot{}, errors.New("gh printed something that is not the PR's JSON")
	}
	if !prSHA.MatchString(view.HeadRefOid) {
		return prSnapshot{}, errors.New("gh did not name the PR's head commit")
	}
	return prSnapshot{head: view.HeadRefOid, state: view.State, checks: judgeChecks(view.StatusCheckRollup)}, nil
}

// ghEnviron is the environment gh runs with: the caller's, minus every AMALIT_* and HADRON_* variable (the
// amalit token, launch grants and host keys among them), with gh's prompts and update notice turned off. The
// enterprise-token variables stay only when the PR is on the caller's own GH_HOST (other than github.com),
// the one case where gh is meant to send them.
func ghEnviron(in []string, host string) []string {
	ghHost := ""
	for _, kv := range in {
		if name, value, _ := strings.Cut(kv, "="); name == "GH_HOST" {
			ghHost = strings.ToLower(strings.TrimSpace(value))
		}
	}
	keepEnterprise := host != "" && host != "github.com" && host == ghHost
	out := make([]string, 0, len(in)+2)
	for _, kv := range in {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "AMALIT_") || strings.HasPrefix(upper, "HADRON_") || upper == "GH_PROMPT_DISABLED" || upper == "GH_NO_UPDATE_NOTIFIER" {
			continue
		}
		if (upper == "GH_ENTERPRISE_TOKEN" || upper == "GITHUB_ENTERPRISE_TOKEN") && !keepEnterprise {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
}

// judgeChecks keeps the newest run of each check and judges it. A check run passes on SUCCESS, NEUTRAL or
// SKIPPED, is pending until COMPLETED, and fails on any other conclusion (one this CLI does not know
// included); a commit status passes on SUCCESS, is pending on PENDING or EXPECTED, and fails otherwise.
func judgeChecks(items []ghRollupItem) []prCheckDTO {
	type kept struct {
		dto     prCheckDTO
		started string
		order   int
	}
	newest := map[string]kept{}
	for i, it := range items {
		var c prCheckDTO
		switch it.Typename {
		case "StatusContext":
			c = prCheckDTO{Name: it.Context, Result: "fail"}
			switch strings.ToUpper(it.State) {
			case "SUCCESS":
				c.Result = "pass"
			case "PENDING", "EXPECTED":
				c.Result = "pending"
			}
		default:
			c = prCheckDTO{Name: it.Name, Workflow: it.WorkflowName, Result: "fail"}
			switch {
			case strings.ToUpper(it.Status) != "COMPLETED":
				c.Result = "pending"
			default:
				switch strings.ToUpper(it.Conclusion) {
				case "SUCCESS", "NEUTRAL", "SKIPPED":
					c.Result = "pass"
				case "":
					c.Result = "pending"
				}
			}
		}
		key := it.Typename + "\x00" + c.Workflow + "\x00" + c.Name
		started := it.StartedAt
		if started == "" || strings.HasPrefix(started, "0001-01-01") {
			// A run that has not started (queued) is newer than any run that has: a queued re-run must not
			// hide behind an older success (#4456 LOCAL F2).
			started = "9999"
		}
		if prev, ok := newest[key]; ok && prev.started > started {
			continue
		}
		prevOrder := i
		if prev, ok := newest[key]; ok {
			prevOrder = prev.order
		}
		newest[key] = kept{dto: c, started: started, order: prevOrder}
	}
	all := make([]kept, 0, len(newest))
	for _, k := range newest {
		all = append(all, k)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].order < all[j].order })
	out := make([]prCheckDTO, 0, len(all))
	for _, k := range all {
		out = append(out, k.dto)
	}
	return out
}

func checkLabel(c prCheckDTO) string {
	if c.Workflow == "" {
		return output.SafeCell(c.Name)
	}
	return output.SafeCell(c.Workflow + " / " + c.Name)
}

func checkNames(checks []prCheckDTO, result string) []string {
	names := []string{}
	for _, c := range checks {
		if c.Result == result {
			names = append(names, checkLabel(c))
		}
	}
	return names
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// resolveWhenGreenPR finds the PR to watch from the build task's pull-request references and --pr, and says
// whether --pr must be added to the task. It reads only; the write happens after the PR is confirmed open.
func resolveWhenGreenPR(ctx context.Context, client graphql.Client, task, flagPR string) (string, []*gen.AgentTaskReferenceInput, bool, error) {
	if flagPR != "" && !prPullURL.MatchString(flagPR) {
		return "", nil, false, exitcode.Newf(exitcode.Usage, "--pr must be a pull request URL, https://github.com/<owner>/<repo>/pull/<number> (the value given is not shown)")
	}
	if flagPR != "" && !prHostAllowed(prHost(flagPR)) {
		return "", nil, false, exitcode.Newf(exitcode.Usage, "--pr names a host other than github.com and your GH_HOST, which --when-green does not ask gh to contact (the value given is not shown)")
	}
	resp, err := gen.PRTaskReferences(ctx, client, task)
	if err != nil {
		return "", nil, false, mapPRErrorFor(err, "freeze", task)
	}
	if resp == nil || resp.AgentTask == nil {
		return "", nil, false, exitcode.Newf(exitcode.NotFound, "task not found or not readable")
	}
	existing := make([]*gen.AgentTaskReferenceInput, 0, len(resp.AgentTask.References)+1)
	var prs []string
	for _, r := range resp.AgentTask.References {
		if r == nil {
			continue
		}
		existing = append(existing, &gen.AgentTaskReferenceInput{Kind: r.Kind, Target: r.Target, Label: r.Label})
		if r.Kind == gen.AgentTaskReferenceKindPullRequest {
			prs = append(prs, r.Target)
		}
	}
	same := func(a, b string) bool { return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/") }
	switch {
	case flagPR != "" && len(prs) == 0:
		return flagPR, append(existing, &gen.AgentTaskReferenceInput{Kind: gen.AgentTaskReferenceKindPullRequest, Target: flagPR}), true, nil
	case flagPR != "":
		for _, p := range prs {
			if same(p, flagPR) {
				return p, nil, false, nil
			}
		}
		return "", nil, false, exitcode.Newf(exitcode.Usage, "the build task already references a different pull request; --pr adds a reference only to a task that has none (values not shown)")
	case len(prs) == 0:
		return "", nil, false, exitcode.Newf(exitcode.Usage, "the build task has no pull-request reference: pass --pr <PR URL> to add it and watch that PR")
	case len(prs) > 1:
		return "", nil, false, exitcode.Newf(exitcode.Usage, "the build task references %d pull requests: pass --pr <PR URL> to name the one to watch", len(prs))
	case !prPullURL.MatchString(prs[0]):
		return "", nil, false, exitcode.Newf(exitcode.Usage, "the build task's pull-request reference is not a pull request URL gh can read (https://github.com/<owner>/<repo>/pull/<number>); fix it with amalit team task update --ref")
	case !prHostAllowed(prHost(prs[0])):
		return "", nil, false, exitcode.Newf(exitcode.Usage, "the build task's pull-request reference names a host other than github.com and your GH_HOST, which --when-green does not ask gh to contact (the value is not shown)")
	}
	return prs[0], nil, false, nil
}

// runFreezeWhenGreen is `pr freeze <task> --when-green`: confirm the PR, add its reference when asked, wait
// for its checks at the head, and freeze that head.
func runFreezeWhenGreen(ctx context.Context, f *cmdutil.Factory, task string, opts prWhenGreenOpts) error {
	client, err := f.GraphQLClient()
	if err != nil {
		return err
	}
	prURL, newRefs, addRef, err := resolveWhenGreenPR(ctx, client, task, opts.pr)
	if err != nil {
		return err
	}
	errOut := f.IOStreams.ErrOut
	snap, err := readPRWithGH(ctx, prURL)
	if err != nil {
		var coded *exitcode.CodedError
		if errors.As(err, &coded) {
			return err
		}
		return exitcode.Newf(exitcode.Unavailable, "could not read the PR with gh: %s (nothing frozen)", err.Error())
	}
	head := snap.head
	if opts.head != "" && !strings.EqualFold(opts.head, head) {
		return exitcode.Newf(exitcode.Conflict, "the PR's head is %s, not the head given: nothing frozen", head)
	}
	if snap.state != "OPEN" {
		return exitcode.Newf(exitcode.Conflict, "the PR is %s, not open: nothing frozen", output.SafeCell(snap.state))
	}
	if addRef {
		input := gen.UpdateAgentTaskInput{References: mustJSON(newRefs)}
		resp, err := gen.PRTaskSetReferences(ctx, client, task, &input)
		if err != nil {
			return mapTaskError(err)
		}
		found := false
		if resp != nil && resp.UpdateAgentTask != nil {
			for _, r := range resp.UpdateAgentTask.References {
				if r != nil && r.Kind == gen.AgentTaskReferenceKindPullRequest && r.Target == prURL {
					found = true
				}
			}
		}
		if !found {
			return exitcode.Newf(exitcode.Unavailable, "the server did not confirm the pull-request reference; check amalit team task get before repeating (nothing frozen)")
		}
		_, _ = fmt.Fprintf(errOut, "added the pull-request reference %s to the build task\n", output.SafeCell(prURL))
	}

	deadline := time.Now().Add(opts.timeout)
	greenReads, failedReads, lastSummary := 0, 0, ""
	for {
		if snap.head != head {
			return exitcode.Newf(exitcode.Conflict, "the PR's head moved from %s to %s while waiting: nothing frozen; freeze the new head once its checks pass", head, snap.head)
		}
		if snap.state != "OPEN" {
			return exitcode.Newf(exitcode.Conflict, "the PR is %s, not open: nothing frozen", output.SafeCell(snap.state))
		}
		failed, pending := checkNames(snap.checks, "fail"), checkNames(snap.checks, "pending")
		if len(failed) > 0 {
			return exitcode.Newf(exitcode.Error, "CI failed at %s: %s; the head is not frozen", shortSHA(head), strings.Join(failed, ", "))
		}
		if len(snap.checks) > 0 && len(pending) == 0 {
			greenReads++
		} else {
			greenReads = 0
		}
		if greenReads >= prWhenGreenStableReads {
			break
		}
		summary := fmt.Sprintf("checks at %s: %d passed, %d pending", shortSHA(head), len(snap.checks)-len(pending), len(pending))
		if len(snap.checks) == 0 {
			summary = fmt.Sprintf("checks at %s: none reported yet", shortSHA(head))
		}
		if summary != lastSummary {
			_, _ = fmt.Fprintln(errOut, summary)
			lastSummary = summary
		}
		if !time.Now().Add(opts.interval).Before(deadline) && greenReads == 0 {
			if len(snap.checks) == 0 {
				return exitcode.Newf(exitcode.Cancelled, "timed out after %s: no checks reported at %s; the head is not frozen", opts.timeout, shortSHA(head))
			}
			return exitcode.Newf(exitcode.Cancelled, "timed out after %s with checks still running at %s: %s; the head is not frozen", opts.timeout, shortSHA(head), strings.Join(pending, ", "))
		}
		select {
		case <-ctx.Done():
			return exitcode.Newf(exitcode.Cancelled, "interrupted while waiting for the checks; the head is not frozen")
		case <-time.After(opts.interval):
		}
		next, err := readPRWithGH(ctx, prURL)
		for err != nil {
			var coded *exitcode.CodedError
			if errors.As(err, &coded) {
				return err
			}
			failedReads++
			if failedReads >= prWhenGreenReadAttempts {
				return exitcode.Newf(exitcode.Unavailable, "could not read the PR with gh %d times in a row: %s (nothing frozen)", failedReads, err.Error())
			}
			select {
			case <-ctx.Done():
				return exitcode.Newf(exitcode.Cancelled, "interrupted while waiting for the checks; the head is not frozen")
			case <-time.After(opts.interval):
			}
			next, err = readPRWithGH(ctx, prURL)
		}
		failedReads = 0
		snap = next
	}

	_, _ = fmt.Fprintf(errOut, "all %d checks passed at %s; freezing it\n", len(snap.checks), shortSHA(head))
	r, err := gen.PRFreeze(ctx, client, task, head)
	if err != nil {
		return mapPRErrorFor(err, "freeze", task)
	}
	if r == nil || r.FreezePullRequestHead == nil {
		return exitcode.Newf(exitcode.Unavailable, "server returned no PR receipt; inspect task/events before repeating the command")
	}
	result := &r.FreezePullRequestHead.PRProtocolReceipt
	if result.Task == nil || result.Action == nil || result.Task.Id == "" || result.Action.Code == "" || result.Action.State == "" {
		return exitcode.Newf(exitcode.Unavailable, "server returned no PR receipt; inspect task/events before repeating the command")
	}
	t, a := result.Task, result.Action
	dto := prFreezeGreenDTO{
		prReceiptDTO: prReceiptDTO{Task: prTaskDTO{ID: t.Id, Handle: t.Handle, Status: string(t.Status)}, Action: cmdutil.ActionAnswerDTO{Code: a.Code, State: string(a.State), TaskLoc: a.TaskLoc, TaskURN: a.TaskUrn}},
		WhenGreen:    prWhenGreenDTO{PR: prURL, Head: head, RefAdded: addRef, Checks: snap.checks},
	}
	return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "%s %s (%s)\n%s\nfrozen %s: %d checks passed on %s\n", output.SafeCell(dto.Task.Handle), output.SafeCell(dto.Task.ID), output.SafeCell(dto.Task.Status), prRegisterLine(dto.Action), head, len(snap.checks), output.SafeCell(prURL))
		return err
	})
}
