//go:generate mockery --name Repository

package api

import (
	"time"

	"github.com/monitoror/monitoror/monitorables/github/api/models"
)

type (
	Repository interface {
		GetCount(query string) (int, error)
		GetChecks(owner, repository, ref string) (*models.Checks, error)
		GetPullRequest(owner, repository string, id int) (*models.PullRequest, error)
		GetPullRequests(owner, repository string) ([]models.PullRequest, error)
		GetCommit(owner, repository, sha string) (*models.Commit, error)
		GetContributions(user string, from, to time.Time) ([]models.Contribution, error)

		// Team board
		GetOwner(owner string) (*models.Owner, error)
		SearchIssues(query string, maxPages int) ([]models.Issue, int, error)
		GetWorkflowRuns(owner, repository string) ([]models.WorkflowRun, error)
		GetWeeklyCommits(owner, repository string) ([]int, error)
		GetOrganizationMembers(organization string) ([]string, error)
	}
)
