package github

import (
	"context"
	"strings"

	"github.com/shurcooL/githubv4"
)

type prIDs struct {
	ID      githubv4.ID
	HeadRef *struct{ ID githubv4.ID }
}

func (c *Client) ids(ctx context.Context, n int) (prIDs, error) {
	var q struct {
		Repository struct {
			PullRequest prIDs `graphql:"pullRequest(number: $number)"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	err := c.gql.Query(ctx, &q, map[string]any{
		"owner":  githubv4.String(c.owner),
		"name":   githubv4.String(c.name),
		"number": githubv4.Int(n),
	})
	return q.Repository.PullRequest, err
}

func (c *Client) MarkReady(ctx context.Context, n int) error {
	p, err := c.ids(ctx, n)
	if err != nil {
		return err
	}
	var m struct {
		MarkPullRequestReadyForReview struct{ ClientMutationID string } `graphql:"markPullRequestReadyForReview(input: $input)"`
	}
	return c.gql.Mutate(ctx, &m, githubv4.MarkPullRequestReadyForReviewInput{PullRequestID: p.ID}, nil)
}

func (c *Client) Merge(ctx context.Context, n int, sha string) error {
	p, err := c.ids(ctx, n)
	if err != nil {
		return err
	}
	var m struct {
		MergePullRequest struct{ ClientMutationID string } `graphql:"mergePullRequest(input: $input)"`
	}
	oid, method := githubv4.GitObjectID(sha), githubv4.PullRequestMergeMethodMerge
	in := githubv4.MergePullRequestInput{PullRequestID: p.ID, ExpectedHeadOid: &oid, MergeMethod: &method}
	if err := c.gql.Mutate(ctx, &m, in, nil); err != nil {
		if strings.Contains(err.Error(), "part of a stack") {
			return c.MergeStacked(ctx, n, sha)
		}
		return err
	}
	if p.HeadRef == nil {
		return nil
	}
	var d struct {
		DeleteRef struct{ ClientMutationID string } `graphql:"deleteRef(input: $input)"`
	}
	return c.gql.Mutate(ctx, &d, githubv4.DeleteRefInput{RefID: p.HeadRef.ID}, nil)
}

func (c *Client) Reply(ctx context.Context, thread, body string, resolve bool) error {
	var m struct {
		AddPullRequestReviewThreadReply struct{ ClientMutationID string } `graphql:"addPullRequestReviewThreadReply(input: $input)"`
	}
	in := githubv4.AddPullRequestReviewThreadReplyInput{
		PullRequestReviewThreadID: githubv4.ID(thread),
		Body:                      githubv4.String(body + c.footer),
	}
	if err := c.gql.Mutate(ctx, &m, in, nil); err != nil {
		return err
	}
	if !resolve {
		return nil
	}
	var r struct {
		ResolveReviewThread struct{ ClientMutationID string } `graphql:"resolveReviewThread(input: $input)"`
	}
	return c.gql.Mutate(ctx, &r, githubv4.ResolveReviewThreadInput{ThreadID: githubv4.ID(thread)}, nil)
}

func (c *Client) CloseParent(ctx context.Context, n int, summary string) error {
	var q struct {
		Repository struct {
			Issue struct{ ID githubv4.ID } `graphql:"issue(number: $number)"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	err := c.gql.Query(ctx, &q, map[string]any{
		"owner":  githubv4.String(c.owner),
		"name":   githubv4.String(c.name),
		"number": githubv4.Int(n),
	})
	if err != nil {
		return err
	}
	id := q.Repository.Issue.ID
	var a struct {
		AddComment struct{ ClientMutationID string } `graphql:"addComment(input: $input)"`
	}
	body := githubv4.String("All sub-issues are closed: " + summary + "." + c.footer)
	if err := c.gql.Mutate(ctx, &a, githubv4.AddCommentInput{SubjectID: id, Body: body}, nil); err != nil {
		return err
	}
	var cl struct {
		CloseIssue struct{ ClientMutationID string } `graphql:"closeIssue(input: $input)"`
	}
	return c.gql.Mutate(ctx, &cl, githubv4.CloseIssueInput{IssueID: id}, nil)
}
