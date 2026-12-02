package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/i-am-tom/ratchet/internal/worker"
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

func TestRetarget(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.Retarget(context.Background(), 8, "main") }, "mutation.json")
	expect(t, bodies, []string{`PATCH /repos/acme/widgets/pulls/8 `, `{"base":"main"}`})
}

func TestRetargetNativeStack(t *testing.T) {
	first := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if first {
			first = false
			data, _ := os.ReadFile(filepath.Join("testdata", "viewer.json"))
			w.Write(data)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		w.Write([]byte(`{"message":"Cannot change the base branch because the pull request is part of a stack."}`))
	}))
	defer srv.Close()
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Retarget(context.Background(), 8, "main"); !errors.Is(err, decide.ErrNativeStack) {
		t.Errorf("err = %v, want ErrNativeStack", err)
	}
}

func TestSnapshotMerged(t *testing.T) {
	s, bodies := snapshot(t, "issues_none.json", "prs_none.json", "merged.json")
	want := []decide.PR{{Number: 20, Author: "intern-beef", Base: "main", Head: "claude/issue-1-bottom",
		Closes: []decide.Issue{{Number: 4}, {Number: 5}}}}
	if !reflect.DeepEqual(s.Merged, want) {
		t.Errorf("got %+v, want %+v", s.Merged, want)
	}
	for _, part := range []string{"pullRequests(states: MERGED", "closingIssuesReferences"} {
		if !strings.Contains(bodies[2], part) {
			t.Errorf("merged request missing %q: %s", part, bodies[2])
		}
	}
}

func TestSnapshotStaleApprovals(t *testing.T) {
	s, bodies := snapshot(t, "issues_none.json", "prs_approvals.json",
		"compare_even.json",
		"history_30_head.json", "diff_rebased.diff",
		"history_30_approved.json", "diff_approved.diff",
		"compare_even.json",
		"history_31_head.json", "diff_changed.diff",
		"history_31_approved.json", "diff_approved.diff",
		"compare_even.json",
		"history_32_head.json", "diff_rebased.diff",
		"history_32_approved.json", "diff_approved.diff", "diff_approved.diff",
		"compare_even.json",
		"history_33_head.json", "diff_approved.diff",
		"history_33_approved.json", "diff_approved.diff",
		"compare_even.json",
		"history_36_head.json", "diff_rebased.diff",
		"history_36_approved.json", "diff_rebased.diff", "diff_other.diff", "diff_rebased.diff",
		"merged_none.json")
	for i, want := range map[int]bool{0: false, 1: true, 2: false, 3: false, 6: false} {
		if got := s.PRs[i].Reviews[0].DiffChanged; got != want {
			t.Errorf("PR #%d DiffChanged = %v, want %v", s.PRs[i].Number, got, want)
		}
	}
	expect(t, bodies[2:30],
		[]string{`GET /repos/acme/widgets/compare/claude/issue-29-lower...3030303030303030303030303030303030303030?per_page=1 `},
		[]string{`associatedPullRequests`, `defaultBranchRef`, `"oid":"3030303030303030303030303030303030303030"`},
		[]string{`GET /repos/acme/widgets/compare/2929292929292929292929292929292929292929...3030303030303030303030303030303030303030 `},
		[]string{`"oid":"3000000000000000000000000000000000000000"`},
		[]string{`GET /repos/acme/widgets/compare/2900000000000000000000000000000000000000...3000000000000000000000000000000000000000 `},
		[]string{`GET /repos/acme/widgets/compare/main...3131313131313131313131313131313131313131?per_page=1 `},
		[]string{`"oid":"3131313131313131313131313131313131313131"`},
		[]string{`GET /repos/acme/widgets/compare/9999999999999999999999999999999999999999...3131313131313131313131313131313131313131 `},
		[]string{`"oid":"3100000000000000000000000000000000000000"`},
		[]string{`GET /repos/acme/widgets/compare/9999999999999999999999999999999999999999...3100000000000000000000000000000000000000 `},
		[]string{`GET /repos/acme/widgets/compare/claude/issue-29-lower...3232323232323232323232323232323232323232?per_page=1 `},
		[]string{`"oid":"3232323232323232323232323232323232323232"`},
		[]string{`GET /repos/acme/widgets/compare/2929292929292929292929292929292929292929...3232323232323232323232323232323232323232 `},
		[]string{`"oid":"3200000000000000000000000000000000000000"`},
		[]string{`GET /repos/acme/widgets/compare/2900000000000000000000000000000000000000...3200000000000000000000000000000000000000 `},
		[]string{`GET /repos/acme/widgets/compare/2900000000000000000000000000000000000000...3200000000000000000000000000000000000000 `},
		[]string{`GET /repos/acme/widgets/compare/main...3333333333333333333333333333333333333333?per_page=1 `},
		[]string{`"oid":"3333333333333333333333333333333333333333"`},
		[]string{`GET /repos/acme/widgets/compare/9999999999999999999999999999999999999999...3333333333333333333333333333333333333333 `},
		[]string{`"oid":"3300000000000000000000000000000000000000"`},
		[]string{`GET /repos/acme/widgets/compare/9999999999999999999999999999999999999999...3300000000000000000000000000000000000000 `},
		[]string{`GET /repos/acme/widgets/compare/claude/issue-29-lower...3636363636363636363636363636363636363636?per_page=1 `},
		[]string{`"oid":"3636363636363636363636363636363636363636"`},
		[]string{`GET /repos/acme/widgets/compare/2929292929292929292929292929292929292929...3636363636363636363636363636363636363636 `},
		[]string{`"oid":"3600000000000000000000000000000000000000"`},
		[]string{`GET /repos/acme/widgets/compare/2901000000000000000000000000000000000000...3600000000000000000000000000000000000000 `},
		[]string{`GET /repos/acme/widgets/compare/2800000000000000000000000000000000000000...2901000000000000000000000000000000000000 `},
		[]string{`GET /repos/acme/widgets/compare/2901000000000000000000000000000000000000...3600000000000000000000000000000000000000 `},
	)
}

func TestUpdateBranch(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.UpdateBranch(context.Background(), 7, "abc") }, "mutation.json")
	expect(t, bodies, []string{`PUT /repos/acme/widgets/pulls/7/update-branch `, `"expected_head_sha":"abc"`})
}

func TestComment(t *testing.T) {
	var id int64
	bodies := act(t, func(c *Client) (err error) {
		id, err = c.Comment(context.Background(), 7, "Hi.")
		return err
	}, "comment.json")
	expect(t, bodies, []string{`POST /repos/acme/widgets/issues/7/comments `, `"body":"Hi.` + footer})
	if id != 3456789300 {
		t.Errorf("id = %d, want 3456789300", id)
	}
}

func TestCreateReview(t *testing.T) {
	bodies := act(t, func(c *Client) error {
		return c.CreateReview(context.Background(), 7, "REQUEST_CHANGES", "Not yet.", []worker.OutputReviewComment{
			{Path: "a.go", Line: 3, Body: "Rename."},
			{Path: "b.go", Line: 9, Side: "LEFT", Body: "Keep this."},
		})
	}, "mutation.json")
	expect(t, bodies, []string{
		`POST /repos/acme/widgets/pulls/7/reviews `,
		`"event":"REQUEST_CHANGES"`, `"body":"Not yet.` + footer,
		`{"body":"Rename.","line":3,"path":"a.go","side":"RIGHT"}`,
		`{"body":"Keep this.","line":9,"path":"b.go","side":"LEFT"}`,
	})
}

func TestCreateReviewOwnPRFallsBackToComment(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "reviews") {
			w.Write([]byte(`{"data":{"viewer":{"login":"intern-beef"}}}`))
			return
		}
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"message":"Can not request changes on your own pull request"}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		for _, want := range []string{`"event":"COMMENT"`, `"body":"Verdict: REQUEST_CHANGES\n\nNot yet.`} {
			if !strings.Contains(string(body), want) {
				t.Errorf("retry missing %s: %s", want, body)
			}
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.CreateReview(context.Background(), 7, "REQUEST_CHANGES", "Not yet.", nil); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want 2", calls)
	}
}

func TestCreatePR(t *testing.T) {
	bodies := act(t, func(c *Client) error {
		return c.CreatePR(context.Background(), "claude/issue-7-thing", "main", "Do the thing", "Closes #7")
	}, "mutation.json")
	expect(t, bodies, []string{
		`POST /repos/acme/widgets/pulls `,
		`"head":"claude/issue-7-thing"`, `"base":"main"`, `"draft":true`,
		`"title":"Do the thing"`, `"body":"Closes #7` + footer,
	})
}

func TestEnsureBodyCloses(t *testing.T) {
	bodies := act(t, func(c *Client) error {
		return c.EnsureBodyCloses(context.Background(), "claude/issue-51-first", 51)
	}, "pulls_head.json", "mutation.json")
	expect(t, bodies,
		[]string{`GET /repos/acme/widgets/pulls?head=acme:claude/issue-51-first `},
		[]string{`PATCH /repos/acme/widgets/pulls/146 `, `{"body":"A body.\n\nCloses #51"}`},
	)
}

func TestEnsureBodyClosesAlreadyThere(t *testing.T) {
	bodies := act(t, func(c *Client) error {
		return c.EnsureBodyCloses(context.Background(), "claude/issue-51-first", 51)
	}, "pulls_head_closes.json")
	expect(t, bodies, []string{`GET /repos/acme/widgets/pulls?head=acme:claude/issue-51-first `})
}

func TestEditPRBody(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.EditPRBody(context.Background(), 12, "New description.\n\nCloses #7") }, "mutation.json")
	expect(t, bodies, []string{`PATCH /repos/acme/widgets/pulls/12 `, `{"body":"New description.\n\nCloses #7\n\n---\n_Generated by ` + "`claude`" + ` via Ratchet_\n"}`})
}

func TestEditIssueBody(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.EditIssueBody(context.Background(), 7, "New body.") }, "mutation.json")
	expect(t, bodies, []string{`PATCH /repos/acme/widgets/issues/7 `, `{"body":"New body."}`})
}

func TestOpenIssue(t *testing.T) {
	var n int
	bodies := act(t, func(c *Client) (err error) {
		n, err = c.OpenIssue(context.Background(), "Follow-up", "Found in #7.")
		return err
	}, "created_issue.json")
	expect(t, bodies, []string{`POST /repos/acme/widgets/issues `, `"title":"Follow-up"`, `"body":"Found in #7.` + footer})
	if n != 52 {
		t.Errorf("number = %d, want 52", n)
	}
}

func TestCreateSubIssue(t *testing.T) {
	var n int
	bodies := act(t, func(c *Client) (err error) {
		n, err = c.CreateSubIssue(context.Background(), 7, "First step", "Do it.")
		return err
	}, "created_issue.json", "mutation.json")
	expect(t, bodies,
		[]string{`POST /repos/acme/widgets/issues `, `"title":"First step"`, `"body":"Part of #7\n\nDo it.` + footer, `"labels":["ready"]`},
		[]string{`POST /repos/acme/widgets/issues/7/sub_issues `, `{"sub_issue_id":99001}`},
	)
	if n != 52 {
		t.Errorf("number = %d, want 52", n)
	}
}

func TestAddBlockedBy(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.AddBlockedBy(context.Background(), 7, 52) }, "created_issue.json", "mutation.json")
	expect(t, bodies,
		[]string{`GET /repos/acme/widgets/issues/52 `},
		[]string{`POST /repos/acme/widgets/issues/7/dependencies/blocked_by `, `{"issue_id":99001}`},
	)
}

func TestAddClosedBy(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.AddClosedBy(context.Background(), 7, 52) },
		"issue_body.json", "mutation.json", "created_issue.json", "mutation.json")
	expect(t, bodies,
		[]string{`GET /repos/acme/widgets/issues/7 `},
		[]string{`PATCH /repos/acme/widgets/issues/7 `, `{"body":"An issue.\n\nClosed by #52"}`},
		[]string{`GET /repos/acme/widgets/issues/52 `},
		[]string{`POST /repos/acme/widgets/issues/7/dependencies/blocked_by `, `{"issue_id":99001}`},
	)
}

func TestAddClosedByOnPR(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.AddClosedBy(context.Background(), 7, 52) },
		"pr_body.json", "mutation.json")
	expect(t, bodies,
		[]string{`GET /repos/acme/widgets/issues/7 `},
		[]string{`PATCH /repos/acme/widgets/issues/7 `, `{"body":"A PR.\n\nClosed by #52"}`},
	)
}

func TestAddClosedByPRTarget(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.AddClosedBy(context.Background(), 7, 40) },
		"issue_body.json", "mutation.json", "pr_body.json")
	expect(t, bodies,
		[]string{`GET /repos/acme/widgets/issues/7 `},
		[]string{`PATCH /repos/acme/widgets/issues/7 `, `{"body":"An issue.\n\nClosed by #40"}`},
		[]string{`GET /repos/acme/widgets/issues/40 `},
	)
}

func TestAddClosedByAlreadyApplied(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.AddClosedBy(context.Background(), 7, 52) },
		"issue_body_closed_by.json")
	expect(t, bodies, []string{`GET /repos/acme/widgets/issues/7 `})
}

func TestCloseRedundant(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.CloseRedundant(context.Background(), 7, "#52") },
		"comment.json", "mutation.json")
	expect(t, bodies,
		[]string{`POST /repos/acme/widgets/issues/7/comments `, `"body":"#52 is resolved, so this is no longer needed.` + footer},
		[]string{`PATCH /repos/acme/widgets/issues/7 `, `{"state":"closed"}`},
	)
}

func TestRemoveReady(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.RemoveReady(context.Background(), 7) }, "mutation.json")
	expect(t, bodies, []string{`DELETE /repos/acme/widgets/issues/7/labels/ready `})
}

func TestRemoveReadyMissingLabel(t *testing.T) {
	first := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if first {
			first = false
			data, _ := os.ReadFile(filepath.Join("testdata", "viewer.json"))
			w.Write(data)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"message":"Label does not exist"}`))
	}))
	defer srv.Close()
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveReady(context.Background(), 7); err != nil {
		t.Errorf("err = %v, want nil", err)
	}
}

func TestRequestReReview(t *testing.T) {
	bodies := act(t, func(c *Client) error { return c.RequestReReview(context.Background(), 7, 601, "aaa", "bbb") },
		"mutation.json", "mutation.json", "mutation.json")
	expect(t, bodies,
		[]string{`PUT /repos/acme/widgets/pulls/7/reviews/601/dismissals `, `"event":"DISMISS"`, `"message":"The diff changed since this approval."`},
		[]string{`POST /repos/acme/widgets/pulls/7/requested_reviewers `, `{"reviewers":["owner","friend"]}`},
		[]string{`POST /repos/acme/widgets/issues/7/comments `, `"body":"The diff changed after your approval (aaa...bbb), so I dismissed it and re-requested your review.` + footer},
	)
}
