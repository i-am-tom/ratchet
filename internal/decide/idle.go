package decide

import "regexp"

var reasons = map[string]bool{
	"awaiting sign-off":                        true,
	"sub-issues awaiting sign-off":             true,
	"sub-issues awaiting approval":             true,
	"waiting on answer":                        true,
	"blocked by #N":                            true,
	"awaiting review":                          true,
	"sub-issues in review":                     true,
	"untrusted author":                         true,
	"has PR #N":                                true,
	"closed by #N":                             true,
	"part of #N":                               true,
	"waiting for #N to merge":                  true,
	"worker failed":                            true,
	"base branch is red":                       true,
	"worker running":                           false,
	"waiting for a worker slot":                false,
	"worker running on #N":                     false,
	"stack worker running":                     false,
	"stack worker running on #N":               false,
	"stack busy (#N)":                          false,
	"approved, worker running":                 false,
	"approved, stack worker running on #N":     false,
	"approved, stack busy (#N)":                false,
	"approved, waiting for CI":                 false,
	"approved, waiting for CI on the new base": false,
	"approved, waiting for mergeability":       false,
	"waiting for #N to retarget":               false,
}

var refs = regexp.MustCompile(`#\d+(, #\d+)*`)

func reason(d Decision) string {
	return refs.ReplaceAllString(d.Detail, "#N")
}

func Idle(s Snapshot, r Running, ds []Decision) bool {
	if len(r.Issues)+len(r.PRs)+len(r.Stacks) > 0 {
		return false
	}
	for _, p := range s.PRs {
		if p.CI == "pending" {
			return false
		}
	}
	for _, d := range ds {
		if d.Action != "skip" || !reasons[reason(d)] {
			return false
		}
	}
	return true
}
