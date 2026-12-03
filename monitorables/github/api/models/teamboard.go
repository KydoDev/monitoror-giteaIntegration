package models

import (
	"fmt"
	"time"
)

type (
	// Owner is a snapshot of a user or an organization: its repositories, most recently pushed first,
	// with what the team board tiles show of them. Read in one GraphQL query.
	Owner struct {
		Organization bool
		Repositories []OwnerRepository
	}

	OwnerRepository struct {
		Name             string
		Archived         bool
		Empty            bool
		PushedAt         time.Time
		DefaultBranch    string
		OpenPullRequests int
		OpenIssues       int
		Milestones       []Milestone
		// Latest release, or latest tag without release; nil without both
		LatestRelease *Release
		// Latest commits of the default branch, newest first
		Commits []BranchCommit
		// Combined status of the checks of the head commit of the default branch (SUCCESS, FAILURE, PENDING, ...),
		// empty when the commit has no check
		ChecksState string
	}

	// Release is a release of a repository, or a tag
	Release struct {
		Tag        string
		Date       time.Time // publication of the release, or date of the tag
		Prerelease bool
	}

	// Milestone is an open milestone of a repository
	Milestone struct {
		Number       int
		Title        string
		DueOn        *time.Time
		OpenIssues   int
		ClosedIssues int
	}

	// BranchCommit is a commit of the default branch of a repository
	BranchCommit struct {
		Message string // first line
		Author  string
		Date    time.Time
	}

	// Issue is an open issue or pull request found by an owner-wide search
	Issue struct {
		Number     int
		Title      string
		Repository string
		Labels     []string
		CreatedAt  time.Time
	}

	// WorkflowRun is a GitHub Actions workflow run
	// See : https://docs.github.com/en/rest/actions/workflow-runs
	WorkflowRun struct {
		ID         int64
		Repository string
		WorkflowID int64  // stable across renames, unlike the name
		Workflow   string // workflow name, or its file path when the file is invalid
		Title      string // commit message or pull request title
		Branch     string
		HeadSHA    string
		Status     string // queued, waiting, in_progress, completed ...
		Conclusion string // success, failure, cancelled, skipped ... (when completed)
		CreatedAt  time.Time
		StartedAt  time.Time // zero when the run has not started
		UpdatedAt  time.Time // completion time of a completed run
	}

	// CommitWeek holds the commits of each day of a week, Sunday first
	CommitWeek struct {
		Start time.Time // Sunday, 00:00 UTC
		Days  [7]int
	}

	// RateLimitError is returned while a GitHub rate limit is reached: no request is sent before Until
	RateLimitError struct {
		Resource string // core, search or graphql
		Until    time.Time
	}
)

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("github %s rate limit reached until %s", e.Resource, e.Until.Format("15:04"))
}
