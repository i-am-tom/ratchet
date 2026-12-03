package github

import (
	"context"
	"strings"
	"testing"
)

func act(t *testing.T, f func(*Client) error, files ...string) []string {
	t.Helper()
	srv, bodies := serve(t, append([]string{"viewer.json"}, files...)...)
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	if err := f(c); err != nil {
		t.Fatal(err)
	}
	return (*bodies)[1:]
}

func expect(t *testing.T, bodies []string, want ...[]string) {
	t.Helper()
	if len(bodies) != len(want) {
		t.Fatalf("got %d requests, want %d: %v", len(bodies), len(want), bodies)
	}
	for i, ws := range want {
		for _, w := range ws {
			if !strings.Contains(bodies[i], w) {
				t.Errorf("request %d missing %s: %s", i, w, bodies[i])
			}
		}
	}
}

var lookupPR = []string{`pullRequest(number: $number)`, `"number":7`, `"owner":"acme"`, `"name":"widgets"`}

func TestMarkReady(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.MarkReady(context.Background(), 7) }, "pr_ids.json", "mutation.json")
	expect(t, bodies, lookupPR, []string{`markPullRequestReadyForReview(input: $input)`, `"input":{"pullRequestId":"PR_7"}`})
}

func TestMerge(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.Merge(context.Background(), 7, "abc") }, "pr_ids.json", "mutation.json", "mutation.json")
	expect(t, bodies,
		lookupPR,
		[]string{`mergePullRequest(input: $input)`, `"pullRequestId":"PR_7"`, `"expectedHeadOid":"abc"`, `"mergeMethod":"MERGE"`},
		[]string{`deleteRef(input: $input)`, `"input":{"refId":"REF_7"}`},
	)
}

func TestMergeFallsBackToStackedOnStackError(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.Merge(context.Background(), 7, "abc") }, "pr_ids.json", "merge_stack_error.json", "mutation.json")
	expect(t, bodies,
		lookupPR,
		[]string{`mergePullRequest(input: $input)`},
		[]string{`PUT /repos/acme/widgets/pulls/7/merge-async`, `"sha":"abc"`, `"merge_action":"direct_merge"`},
	)
}

func TestMergeHeadAlreadyDeleted(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.Merge(context.Background(), 7, "abc") }, "pr_ids_no_head.json", "mutation.json")
	expect(t, bodies, lookupPR, []string{`mergePullRequest(input: $input)`})
}

func TestReply(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.Reply(context.Background(), "RT_1", "Done.", true) }, "mutation.json", "mutation.json")
	expect(t, bodies,
		[]string{`addPullRequestReviewThreadReply(input: $input)`, `"pullRequestReviewThreadId":"RT_1"`, `"body":"Done.` + footer},
		[]string{`resolveReviewThread(input: $input)`, `"threadId":"RT_1"`},
	)
}

func TestReplyWithoutResolve(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.Reply(context.Background(), "RT_1", "Done.", false) }, "mutation.json")
	expect(t, bodies, []string{`addPullRequestReviewThreadReply(input: $input)`})
}

func TestCloseParent(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.CloseParent(context.Background(), 5, "#3, #4") }, "issue_id.json", "mutation.json", "mutation.json")
	expect(t, bodies,
		[]string{`issue(number: $number)`, `"number":5`},
		[]string{`addComment(input: $input)`, `"subjectId":"I_5"`, `"body":"All sub-issues are closed: #3, #4.` + footer},
		[]string{`closeIssue(input: $input)`, `"input":{"issueId":"I_5"}`},
	)
}
