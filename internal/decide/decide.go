package decide

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var ErrNativeStack = errors.New("pull request is part of a native stack")

type Action string

const (
	Skip            Action = "skip"
	SpawnIssue      Action = "spawn issue worker"
	SpawnDiscussion Action = "spawn discussion worker"
	SpawnStack      Action = "spawn stack worker"
	SpawnPR         Action = "spawn PR worker"
	SpawnReview     Action = "spawn review worker"
	MarkReady       Action = "mark ready"
	Merge           Action = "merge"
	MergeStacked    Action = "merge stacked"
	UpdateBranch    Action = "update branch"
	UpdateStack     Action = "update stack"
	RequestReReview Action = "request re-review"
	CloseParent     Action = "close parent"
	CloseRedundant  Action = "close redundant"
	CreateSubIssues Action = "create sub-issues"
	Delete          Action = "delete"
	ReportFailed    Action = "report failed worker"
	Retarget        Action = "retarget"
	OpenIssue       Action = "open issue"
)

func (a Action) Worker() string {
	switch a {
	case SpawnIssue:
		return "issue"
	case SpawnDiscussion:
		return "discussion"
	case SpawnStack:
		return "stack"
	case SpawnPR:
		return "pr"
	case SpawnReview:
		return "review"
	}
	return ""
}

func (a Action) spawns() bool {
	return a.Worker() != ""
}

func (a Action) merges() bool {
	return a == Merge || a == MergeStacked
}

type Snapshot struct {
	Bot        string    `yaml:"bot"`
	Trusted    []string  `yaml:"trusted"`
	Default    Branch    `yaml:"default"`
	Issues     []Issue   `yaml:"issues"`
	PRs        []PR      `yaml:"prs"`
	Merged     []PR      `yaml:"merged"`
	Now        time.Time `yaml:"now"`
	Tasks      []Task    `yaml:"tasks"`
	TaskTitles []string  `yaml:"task_titles"` // titles of recent issues opened by the bot, open or closed
}

type Branch struct {
	Name  string `yaml:"name"`
	CI    string `yaml:"ci"`
	Check string `yaml:"check"`
}

type Issue struct {
	Number    int        `yaml:"number"`
	Author    string     `yaml:"author"`
	Title     string     `yaml:"title"`
	Body      string     `yaml:"body"`
	Comments  []Comment  `yaml:"comments"`
	SubIssues []SubIssue `yaml:"sub_issues"`
	PRs       []int      `yaml:"prs"`
	BlockedBy []int      `yaml:"blocked_by"`
	ClosedBy  []int      `yaml:"closed_by"`
	Ready     bool       `yaml:"ready"`
	ReadyAt   time.Time  `yaml:"ready_at"`
}

type SubIssue struct {
	Number int    `yaml:"number"`
	State  string `yaml:"state"`
}

type PR struct {
	Number    int       `yaml:"number"`
	Author    string    `yaml:"author"`
	Title     string    `yaml:"title"`
	Draft     bool      `yaml:"draft"`
	Base      string    `yaml:"base"`
	Head      string    `yaml:"head"`
	SHA       string    `yaml:"sha"`
	CI        string    `yaml:"ci"`
	Mergeable string    `yaml:"mergeable"`
	Behind    bool      `yaml:"behind"`
	Reviews   []Review  `yaml:"reviews"`
	Comments  []Comment `yaml:"comments"`
	Threads   []Thread  `yaml:"threads"`
	Closes    []Issue   `yaml:"closes"`
	ClosedBy  []int     `yaml:"closed_by"`
}

type Comment struct {
	ID     int64     `yaml:"id"`
	Author string    `yaml:"author"`
	Body   string    `yaml:"body"`
	At     time.Time `yaml:"at"`
}

type Review struct {
	ID          int64     `yaml:"id"`
	Commit      string    `yaml:"commit"`
	Author      string    `yaml:"author"`
	State       string    `yaml:"state"`
	Body        string    `yaml:"body"`
	At          time.Time `yaml:"at"`
	DiffChanged bool      `yaml:"diff_changed"`
}

type Thread struct {
	Resolved bool      `yaml:"resolved"`
	Comments []Comment `yaml:"comments"`
}

type Running struct {
	Limit  int      `yaml:"limit"`
	Issues []int    `yaml:"issues"`
	PRs    []int    `yaml:"prs"`
	Stacks []int    `yaml:"stacks"`
	Failed []Failed `yaml:"failed"`
}

type Failed struct {
	Kind   string `yaml:"kind"`
	Number int    `yaml:"number"`
	State  string `yaml:"state"`
	Status string `yaml:"status"`
	Log    string `yaml:"log"`
	Output string `yaml:"output"`
	Report int64  `yaml:"report"`
}

type Decision struct {
	Kind        string
	Number      int
	Ref         string
	Action      Action
	Detail      string
	Reason      string
	Body        string
	LastComment time.Time
	State       string
	Adopt       []string
	Stacked     bool
	RemoveReady bool
	Covers      []int
	Layers      []int
	SubIssues   []Proposed
}

func (d Decision) Name() string {
	if d.Ref != "" {
		return d.Ref
	}
	return fmt.Sprintf("#%d", d.Number)
}

func (d Decision) String() string {
	s := fmt.Sprintf("%s %s: %s", d.Kind, d.Name(), d.Action)
	if d.Detail != "" {
		s += ": " + d.Detail
	}
	if len(d.Covers) > 0 {
		s += ", covers " + Refs(d.Covers)
	}
	if d.Action == SpawnDiscussion && d.RemoveReady {
		s += ", removes ready on comment"
	}
	if !d.LastComment.IsZero() {
		s += " (seen " + d.LastComment.UTC().Format(time.RFC3339) + ")"
	}
	return s
}

func Decide(s Snapshot, r Running) []Decision {
	var ds []Decision
	if d, ok := s.redDefault(); ok {
		ds = append(ds, d)
	}
	ds = append(ds, s.tasks()...)
	for _, i := range s.Issues {
		d := s.failed(r, "issue", i.Number, issue(s, r, i))
		d.Kind, d.Number, d.LastComment = "issue", i.Number, s.last(i.Comments).At
		ds = append(ds, d)
	}
	prs := make([]Decision, len(s.PRs))
	for k, p := range s.PRs {
		prs[k] = s.failed(r, "pr", p.Number, pr(s, r, p))
	}
	s.stacks(prs)
	s.oneMergePerBase(prs)
	for k, p := range s.PRs {
		d := s.carryApproval(p, prs[k])
		d.Kind, d.Number, d.LastComment = "pr", p.Number, s.lastPR(p).At
		ds = append(ds, d)
	}
	for _, p := range s.Merged {
		if p.Author != s.Bot {
			continue
		}
		d := Decision{Action: Delete}
		if k := s.above(p); k >= 0 {
			d = skip("waiting for #N to retarget", s.PRs[k].Number)
		}
		d.Kind, d.Ref = "branch", p.Head
		ds = append(ds, d)
	}
	r.throttle(ds)
	return ds
}

func (r Running) throttle(ds []Decision) {
	if r.Limit == 0 {
		return
	}
	free := r.Limit - len(r.Issues) - len(r.PRs) - len(r.Stacks)
	for rank := 0; rank <= 2; rank++ {
		for k, d := range ds {
			if !d.Action.spawns() || spawnRank(d.Action) != rank {
				continue
			}
			if free > 0 {
				free--
				continue
			}
			ds[k].Action, ds[k].Detail, ds[k].Reason = Skip, "waiting for a worker slot", "waiting for a worker slot"
		}
	}
}

func spawnRank(action Action) int {
	switch action {
	case SpawnPR:
		return 0
	case SpawnStack:
		return 1
	}
	return 2
}

func (s Snapshot) failed(r Running, kind string, n int, d Decision) Decision {
	if !d.Action.spawns() {
		return d
	}
	for _, f := range r.Failed {
		switch {
		case f.Kind != kind || f.Number != n || s.state(kind, n, f.Report) != f.State:
		case f.Report == 0:
			return Decision{Action: ReportFailed, Detail: f.Status, Body: session(f.Output)}
		default:
			return skip("worker failed")
		}
	}
	d.State = s.state(kind, n, 0)
	return d
}

func session(output string) string {
	output = strings.TrimRight(output, "\n")
	if output == "" {
		return ""
	}
	fence := "```"
	for strings.Contains(output, fence) {
		fence += "`"
	}
	return "<details>\n<summary>Worker session</summary>\n\n" + fence + "\n" + output + "\n" + fence + "\n\n</details>"
}

func (s Snapshot) state(kind string, n int, ignore int64) string {
	if kind == "pr" {
		for _, p := range s.PRs {
			if p.Number == n {
				cs := p.comments()
				for _, i := range p.Closes {
					cs = append(cs, i.Comments...)
				}
				return fmt.Sprintf("sha %s, comment %d", p.SHA, s.latest(cs, ignore))
			}
		}
	}
	i := s.find(n)
	prs := slices.Clone(i.PRs)
	for _, sub := range i.SubIssues {
		prs = append(prs, s.find(sub.Number).PRs...)
	}
	return fmt.Sprintf("comment %d, PRs %v, sub-issues %d", s.latest(i.Comments, ignore), prs, len(i.SubIssues))
}

func (s Snapshot) latest(cs []Comment, ignore int64) int64 {
	var id int64
	for _, c := range cs {
		if c.ID == ignore || !s.trusted(c.Author) && c.Author != s.Bot {
			continue
		}
		id = max(id, c.ID)
	}
	return id
}

func issue(s Snapshot, r Running, i Issue) Decision {
	if p := s.closedBy(i.Number); p != 0 {
		return skip("closed by #N", p)
	}
	if len(i.ClosedBy) > 0 && (s.trusted(i.Author) || i.Author == s.Bot) {
		if n, ok := s.resolved(i.ClosedBy); ok {
			return Decision{Action: CloseRedundant, Detail: fmt.Sprintf("#%d", n)}
		}
		return s.discuss(r, i, skip("closed by #N (open)", i.ClosedBy[0]))
	}
	if p := s.parentOf(i.Number); p != 0 {
		d := skip("part of #N", p)
		if len(i.PRs) > 0 || slices.Contains(r.Stacks, p) || issue(s, r, s.find(p)).Action == SpawnStack && !s.awaitingSignOff(i) {
			return d
		}
		return s.discuss(r, i, d)
	}
	if len(i.SubIssues) > 0 && len(i.BlockedBy) == 0 {
		return parent(s, r, i)
	}
	switch {
	case len(i.PRs) > 0:
		return skip("has PR #N", i.PRs[0])
	case !s.trusted(i.Author) && i.Author != s.Bot:
		return skip("untrusted author")
	case len(i.BlockedBy) > 0:
		return s.discuss(r, i, skip("blocked by #N", i.BlockedBy[0]))
	}
	if subs := s.proposal(i); len(subs) > 0 {
		switch {
		case slices.Contains(r.Issues, i.Number):
			return skip("worker running")
		case !i.Ready:
			return s.discuss(r, i, skip("sub-issues awaiting approval"))
		}
		titles := make([]string, len(subs))
		for k, sub := range subs {
			titles[k] = sub.Title
		}
		return Decision{Action: CreateSubIssues, Detail: strings.Join(titles, ", "), SubIssues: subs}
	}
	switch {
	case s.awaitingSignOff(i):
		return s.discuss(r, i, skip("awaiting sign-off"))
	case s.unanswered(i):
		return skip("waiting on answer")
	case slices.Contains(r.Issues, i.Number):
		return skip("worker running")
	}
	return Decision{Action: SpawnIssue}
}

func (s Snapshot) discuss(r Running, i Issue, d Decision) Decision {
	_, ok := s.pending(i.Comments, s.seen(i.Comments))
	if !ok && !(s.last(i.Comments).Author == "" && s.awaitingSignOff(i) && s.trusted(i.Author)) {
		return d
	}
	if slices.Contains(r.Issues, i.Number) {
		return skip("worker running")
	}
	return Decision{Action: SpawnDiscussion, RemoveReady: !i.Ready}
}

func (s Snapshot) awaitingSignOff(i Issue) bool {
	return !i.Ready
}

func (s Snapshot) unanswered(i Issue) bool {
	c := s.last(i.Comments)
	if c.Author != s.Bot || !c.At.After(i.ReadyAt) || strings.Contains(c.Body, DiscussionMarker) || strings.Contains(c.Body, BlockedMarker) {
		return false
	}
	_, ok := s.pending(i.Comments, s.seen(i.Comments))
	return !ok
}

func parent(s Snapshot, r Running, i Issue) Decision {
	var all, open, todo, unsigned, busy []int
	var adopt []string
	if slices.Contains(r.Issues, i.Number) {
		busy = append(busy, i.Number)
	}
	for _, sub := range i.SubIssues {
		all = append(all, sub.Number)
		if sub.State != "open" {
			continue
		}
		open = append(open, sub.Number)
		switch si := s.find(sub.Number); {
		case s.closedBy(si.Number) != 0:
		case len(si.ClosedBy) > 0:
		case len(si.PRs) > 0:
			for _, p := range si.PRs {
				if slices.Contains(r.PRs, p) {
					busy = append(busy, p)
				}
			}
			if h := s.headOf(si.PRs[0]); h != "" {
				adopt = append(adopt, h)
			}
		case s.awaitingSignOff(si):
			unsigned = append(unsigned, sub.Number)
		default:
			todo = append(todo, sub.Number)
		}
	}
	switch {
	case !s.trusted(i.Author) && i.Author != s.Bot:
		return skip("untrusted author")
	case len(open) == 0:
		return Decision{Action: CloseParent, Detail: Refs(all)}
	case slices.Contains(r.Stacks, i.Number):
		return skip("stack worker running")
	case len(busy) > 0:
		return skip("worker running on #N", busy...)
	case len(todo) == 0 && len(unsigned) == 0:
		return skip("sub-issues in review")
	case len(todo) == 0:
		return s.discuss(r, i, skip("sub-issues awaiting sign-off"))
	}
	return Decision{Action: SpawnStack, Detail: Refs(todo), Layers: todo, Adopt: adopt}
}

func (s Snapshot) headOf(pr int) string {
	for _, q := range s.PRs {
		if q.Number == pr {
			return q.Head
		}
	}
	return ""
}

func (s Snapshot) resolved(ns []int) (int, bool) {
	for _, n := range ns {
		if !s.openItem(n) {
			return n, true
		}
	}
	return 0, false
}

func (s Snapshot) openItem(n int) bool {
	for _, i := range s.Issues {
		if i.Number == n {
			return true
		}
	}
	for _, p := range s.PRs {
		if p.Number == n {
			return true
		}
	}
	return false
}

var closedByLine = regexp.MustCompile(`(?mi)^closed by #(\d+)\s*$`)

func ClosedByTrailer(n int) string {
	return fmt.Sprintf("Closed by #%d", n)
}

func ParseClosedBy(body string) []int {
	var ns []int
	for _, m := range closedByLine.FindAllStringSubmatch(body, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && !slices.Contains(ns, n) {
			ns = append(ns, n)
		}
	}
	return ns
}

func (s Snapshot) closedBy(n int) int {
	for _, p := range s.Merged {
		for _, i := range p.Closes {
			if i.Number == n {
				return p.Number
			}
		}
	}
	return 0
}

func (s Snapshot) parentOf(n int) int {
	for _, i := range s.Issues {
		for _, sub := range i.SubIssues {
			if sub.Number == n {
				return i.Number
			}
		}
	}
	return 0
}

func (s Snapshot) stackOf(r Running, pr int) int {
	for _, i := range s.Issues {
		if p := s.parentOf(i.Number); p != 0 && slices.Contains(i.PRs, pr) && slices.Contains(r.Stacks, p) {
			return p
		}
	}
	return 0
}

func (s Snapshot) find(n int) Issue {
	for _, i := range s.Issues {
		if i.Number == n {
			return i
		}
	}
	return Issue{Number: n}
}

func pr(s Snapshot, r Running, p PR) Decision {
	if !s.trusted(p.Author) && p.Author != s.Bot {
		if v := s.LatestReview(p); v.State == "APPROVED" && v.DiffChanged {
			return Decision{Action: RequestReReview}
		}
		switch {
		case !s.approved(p):
			return skip("untrusted author")
		case s.baseRed(p):
			return skip("base branch is red")
		}
		return s.merge(p)
	}
	switch n := s.stackOf(r, p.Number); {
	case n != 0:
		return skip("stack worker running on #N", n)
	case slices.Contains(r.PRs, p.Number):
		return skip("worker running")
	case s.mergedBase(p) != "":
		return Decision{Action: Retarget, Detail: s.mergedBase(p)}
	}
	if len(p.ClosedBy) > 0 {
		if n, ok := s.resolved(p.ClosedBy); ok {
			return Decision{Action: CloseRedundant, Detail: fmt.Sprintf("#%d", n)}
		}
		return skip("closed by #N (open)", p.ClosedBy[0])
	}
	if why := s.outstanding(p); len(why) > 0 {
		d := s.spawnPR(p, strings.Join(why, ", "))
		if p.Mergeable == "no" {
			for k, n := s.above(p), 0; k >= 0 && n < len(s.PRs); k, n = s.above(s.PRs[k]), n+1 {
				d.Covers = append(d.Covers, s.PRs[k].Number)
			}
		}
		return d
	}
	if v := s.LatestReview(p); v.State == "APPROVED" && v.DiffChanged {
		return Decision{Action: RequestReReview}
	}
	if s.baseRed(p) {
		return skip("base branch is red")
	}
	if s.approved(p) {
		return s.merge(p)
	}
	if p.Draft && p.CI == "success" {
		return Decision{Action: MarkReady}
	}
	if p.CI == "success" && !s.reviewedByBot(p) {
		return Decision{Action: SpawnReview}
	}
	if s.changesRequestedByBot(p) {
		return s.spawnPR(p, "changes requested")
	}
	return skip("awaiting review")
}

func (s Snapshot) merge(p PR) Decision {
	switch b := s.below(p); {
	case p.CI != "success":
		return skip("approved, waiting for CI")
	case p.Mergeable != "yes":
		return skip("approved, waiting for mergeability")
	case b >= 0:
		return skip("waiting for #N to merge", s.PRs[b].Number)
	case p.Behind:
		if k := s.above(p); k >= 0 {
			d := Decision{Action: UpdateStack, Adopt: []string{p.Head}}
			for n := 0; k >= 0 && n < len(s.PRs); k, n = s.above(s.PRs[k]), n+1 {
				d.Adopt = append(d.Adopt, s.PRs[k].Head)
			}
			return d
		}
		return Decision{Action: UpdateBranch}
	case s.above(p) >= 0:
		return Decision{Action: MergeStacked}
	}
	return Decision{Action: Merge}
}

// changesRequestedByBot reports whether the bot's latest review on the current
// head requested changes, either natively or as the COMMENTED fallback GitHub
// forces on the bot's own PRs, whose body opens with "Verdict:
// REQUEST_CHANGES". It reports false once a worker has already run for that
// review (a seen marker postdates it), or once the bot has requested changes
// on two distinct commits of the same PR, so the owner breaks the tie instead
// of the PR and review workers ping-ponging indefinitely.
func (s Snapshot) changesRequestedByBot(p PR) bool {
	var latest Review
	commits := map[string]bool{}
	for _, v := range p.Reviews {
		if v.Author != s.Bot {
			continue
		}
		if s.requestedChanges(v) {
			commits[v.Commit] = true
		}
		if v.Commit == p.SHA && !v.At.Before(latest.At) {
			latest = v
		}
	}
	return s.requestedChanges(latest) && len(commits) < 2 && !s.seen(p.comments()).After(latest.At)
}

func (s Snapshot) requestedChanges(v Review) bool {
	return v.State == "CHANGES_REQUESTED" ||
		v.Author == s.Bot && v.State == "COMMENTED" && strings.HasPrefix(v.Body, "Verdict: REQUEST_CHANGES")
}

func (s Snapshot) reviewedByBot(p PR) bool {
	for _, v := range p.Reviews {
		if v.Author == s.Bot && v.Commit == p.SHA {
			return true
		}
	}
	return false
}

func (s Snapshot) outstanding(p PR) []string {
	var why []string
	if p.CI == "failure" && !s.baseRed(p) {
		why = append(why, "CI failed")
	}
	if p.Mergeable == "no" {
		why = append(why, "conflicts")
	}
	all := p.comments()
	for _, i := range p.Closes {
		all = append(all, i.Comments...)
	}
	seen := s.seen(all)
	convos := [][]Comment{p.Comments}
	for _, t := range p.Threads {
		if !t.Resolved {
			convos = append(convos, t.Comments)
		}
	}
	for _, i := range p.Closes {
		convos = append(convos, i.Comments)
	}
	for _, cs := range convos {
		if _, ok := s.pending(cs, seen); ok {
			return append(why, "new comment")
		}
	}
	return why
}

func (s Snapshot) carryApproval(p PR, d Decision) Decision {
	switch d.Reason {
	case "worker running", "stack worker running on #N", "stack busy (#N)":
		if s.approved(p) && !s.LatestReview(p).DiffChanged {
			d.Detail, d.Reason = "approved, "+d.Detail, "approved, "+d.Reason
		}
	}
	return d
}

func (s Snapshot) stacks(ds []Decision) {
	roots := make([]int, len(s.PRs))
	depths := make([]int, len(s.PRs))
	busy := map[int]int{}
	for k := range s.PRs {
		roots[k] = k
		for j := s.below(s.PRs[k]); j >= 0 && depths[k] < len(s.PRs); j = s.below(s.PRs[j]) {
			roots[k], depths[k] = j, depths[k]+1
		}
		if ds[k].Action != SpawnPR && ds[k].Reason != "worker running" {
			continue
		}
		if b, ok := busy[roots[k]]; !ok || rank(ds[k], depths[k]) < rank(ds[b], depths[b]) {
			busy[roots[k]] = k
		}
	}
	for k := range s.PRs {
		if b, ok := busy[roots[k]]; ok && b != k && !(ds[k].Action.merges() && ds[b].Reason == "worker running") {
			ds[k] = skip("stack busy (#N)", s.PRs[b].Number)
		}
	}
}

func (s Snapshot) oneMergePerBase(ds []Decision) {
	merging := map[string]bool{}
	for k, p := range s.PRs {
		if ds[k].Action.merges() {
			if merging[p.Base] {
				ds[k] = skip("approved, waiting for CI on the new base")
			}
			merging[p.Base] = true
		}
	}
	for k, p := range s.PRs {
		if (ds[k].Action == UpdateBranch || ds[k].Action == UpdateStack) && merging[p.Base] {
			ds[k] = skip("approved, waiting for CI on the new base")
		}
	}
}

func rank(d Decision, depth int) int {
	if d.Reason == "worker running" {
		return depth
	}
	return depth + 1<<30
}

func (s Snapshot) spawnPR(p PR, detail string) Decision {
	d := Decision{Action: SpawnPR, Detail: detail}
	if s.above(p) < 0 && s.below(p) < 0 {
		return d
	}
	for j, n := s.below(p), 0; j >= 0 && n < len(s.PRs); j, n = s.below(s.PRs[j]), n+1 {
		p = s.PRs[j]
	}
	d.Stacked, d.Adopt = true, []string{p.Head}
	for k, n := s.above(p), 0; k >= 0 && n < len(s.PRs); k, n = s.above(s.PRs[k]), n+1 {
		d.Adopt = append(d.Adopt, s.PRs[k].Head)
	}
	return d
}

func (s Snapshot) below(p PR) int {
	for j, q := range s.PRs {
		if q.Head == p.Base {
			return j
		}
	}
	return -1
}

func (s Snapshot) above(p PR) int {
	for k, q := range s.PRs {
		if q.Base == p.Head {
			return k
		}
	}
	return -1
}

func (s Snapshot) mergedBase(p PR) string {
	for _, q := range s.Merged {
		if q.Head == p.Base {
			return q.Base
		}
	}
	return ""
}

func (s Snapshot) LatestReview(p PR) Review {
	var l Review
	for _, v := range p.Reviews {
		if s.trusted(v.Author) && !v.At.Before(l.At) {
			l = v
		}
	}
	return l
}

func (s Snapshot) approved(p PR) bool {
	v := s.LatestReview(p)
	for _, c := range p.comments() {
		if s.trusted(c.Author) && c.At.After(v.At) {
			return false
		}
	}
	return v.State == "APPROVED"
}

func (s Snapshot) baseRed(p PR) bool {
	return p.CI == "failure" && p.Base == s.Default.Name && s.Default.CI == "failure"
}

func BaseIssueTitle(branch, check string) string {
	t := "CI is failing on " + branch
	if check != "" {
		t += ": " + check
	}
	return t
}

func (s Snapshot) redDefault() (Decision, bool) {
	if s.Default.CI != "failure" {
		return Decision{}, false
	}
	for _, i := range s.Issues {
		if strings.HasPrefix(i.Title, BaseIssueTitle(s.Default.Name, "")) {
			return Decision{}, false
		}
	}
	return Decision{Kind: "branch", Ref: s.Default.Name, Action: OpenIssue, Detail: s.Default.Check}, true
}

func Refs(ns []int) string {
	ss := make([]string, len(ns))
	for k, n := range ns {
		ss[k] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(ss, ", ")
}

func skip(reason string, ns ...int) Decision {
	d := Decision{Action: Skip, Detail: reason, Reason: reason}
	if len(ns) > 0 {
		d.Detail = strings.Replace(reason, "#N", Refs(ns), 1)
	}
	return d
}

func (s Snapshot) trusted(login string) bool {
	return slices.Contains(s.Trusted, login)
}

func (s Snapshot) last(cs []Comment) Comment {
	var l Comment
	for _, c := range cs {
		if (s.trusted(c.Author) || c.Author == s.Bot) && !c.At.Before(l.At) {
			l = c
		}
	}
	return l
}

func (s Snapshot) lastPR(p PR) Comment {
	cs := p.comments()
	for _, i := range p.Closes {
		cs = append(cs, i.Comments...)
	}
	return s.last(cs)
}

func (p PR) comments() []Comment {
	cs := slices.Clone(p.Comments)
	for _, t := range p.Threads {
		cs = append(cs, t.Comments...)
	}
	return cs
}
