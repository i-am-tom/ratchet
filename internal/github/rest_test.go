package github

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/i-am-tom/ratchet/internal/decide"
)

func TestMergeStacked(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.MergeStacked(context.Background(), 7, "abc") }, "mutation.json")
	expect(t, bodies, []string{
		`PUT /repos/acme/widgets/pulls/7/merge-async `,
		`"sha":"abc"`, `"merge_method":"merge"`, `"merge_action":"direct_merge"`,
	})
}

func TestDeleteBranch(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.DeleteBranch(context.Background(), "claude/issue-1-bottom") }, "mutation.json")
	expect(t, bodies, []string{`DELETE /repos/acme/widgets/git/refs/heads/claude/issue-1-bottom `})
}

func TestSnapshotMerged(t *testing.T) {
	s, bodies := snapshot(t, "issues_none.json", "prs_none.json", "merged.json")
	want := []decide.PR{{Number: 20, Author: "intern-beef", Head: "claude/issue-1-bottom"}}
	if !reflect.DeepEqual(s.Merged, want) {
		t.Errorf("got %+v, want %+v", s.Merged, want)
	}
	if !strings.Contains(bodies[2], "pullRequests(states: MERGED") {
		t.Errorf("merged request: %s", bodies[2])
	}
}
