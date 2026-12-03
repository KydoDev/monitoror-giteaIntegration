//go:build !faker

package usecase

import (
	"errors"
	"testing"
	"time"

	coreModels "github.com/monitoror/monitoror/models"
	"github.com/monitoror/monitoror/monitorables/github/api/mocks"
	"github.com/monitoror/monitoror/monitorables/github/api/models"
	"github.com/monitoror/monitoror/pkg/teamboard"

	. "github.com/AlekSi/pointer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

var boardNow = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func newBoardUsecase(repository *mocks.Repository) *githubUsecase {
	gu := NewGithubUsecase(repository).(*githubUsecase)
	gu.now = func() time.Time { return boardNow }
	return gu
}

func boardOwner() *models.Owner {
	return &models.Owner{
		Organization: true,
		Repositories: []models.OwnerRepository{
			{
				Name: "api", DefaultBranch: "main", OpenPullRequests: 2, OpenIssues: 3, ChecksState: "FAILURE",
				Milestones: []models.Milestone{
					{Number: 2, Title: "later", OpenIssues: 1},
					{Number: 1, Title: "v2", DueOn: ToTime(boardNow.AddDate(0, 0, 2)), OpenIssues: 1, ClosedIssues: 1},
				},
				Commits: []models.BranchCommit{{Message: "fix: login", Author: "alice", Date: boardNow.Add(-2 * time.Hour)}},
			},
			{
				Name: "web", DefaultBranch: "develop",
				Milestones: []models.Milestone{{Number: 1, Title: "late", DueOn: ToTime(boardNow.AddDate(0, 0, -1)), OpenIssues: 4}},
				Commits:    []models.BranchCommit{{Message: "feat: home", Author: "bob", Date: boardNow.Add(-time.Hour)}},
			},
			{Name: "old", Archived: true, Milestones: []models.Milestone{{Title: "hidden"}}, Commits: []models.BranchCommit{{Message: "hidden"}}},
			{Name: "new", Empty: true},
		},
	}
}

func TestPullRequests(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil).Once()
	mockRepository.On("SearchIssues", "org:acme is:pr is:open archived:false", maxSearchPages).Return([]models.Issue{
		{Number: 1, Title: "Old", Repository: "api", CreatedAt: boardNow.AddDate(0, 0, -5)},
		{Number: 2, Title: "New", Repository: "web", CreatedAt: boardNow.Add(-3 * time.Hour)},
	}, 42, nil).Once()
	gu := newBoardUsecase(mockRepository)

	tile, err := gu.PullRequests(&models.ListParams{Owner: "acme", Limit: 1})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Equal(t, []string{"42"}, tile.Metrics.Values)
		assert.Equal(t, []coreModels.TileItem{{Label: "#1 Old", Detail: "api · 5d"}}, tile.Items)
	}

	// Cached: no new request
	_, err = gu.PullRequests(&models.ListParams{Owner: "acme"})
	assert.NoError(t, err)
	mockRepository.AssertExpectations(t)
}

func TestPullRequests_UserAndErrors(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "john").Return(&models.Owner{}, nil)
	mockRepository.On("SearchIssues", "user:john is:pr is:open archived:false", maxSearchPages).Return(nil, 0, errors.New("boom"))
	mockRepository.On("GetOwner", "ghost").Return(nil, errors.New("not found"))

	gu := newBoardUsecase(mockRepository)
	_, err := gu.PullRequests(&models.ListParams{Owner: "john"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load pull requests", err.Error())
	}
	_, err = gu.PullRequests(&models.ListParams{Owner: "ghost"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load pull requests", err.Error())
	}
	mockRepository.AssertExpectations(t)
}

func TestPullRequests_RateLimited(t *testing.T) {
	until := time.Date(2026, 11, 20, 13, 5, 0, 0, time.Local)
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(nil, &models.RateLimitError{Resource: "graphql", Until: until})

	_, err := newBoardUsecase(mockRepository).PullRequests(&models.ListParams{Owner: "acme"})
	if assert.Error(t, err) {
		assert.Equal(t, "GitHub rate limit reached, retrying at 13:05", err.Error())
	}
}

func TestIssues(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("SearchIssues", "org:acme is:issue is:open archived:false", maxSearchPages).Return([]models.Issue{
		{Number: 1, Title: "Feature", Repository: "api", CreatedAt: boardNow.AddDate(0, 0, -9)},
		{Number: 2, Title: "Crash", Repository: "web", Labels: []string{"Bug"}, CreatedAt: boardNow.AddDate(0, 0, -1)},
	}, 2, nil)

	tile, err := newBoardUsecase(mockRepository).Issues(&models.IssuesListParams{Owner: "acme"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.WarningStatus, tile.Status)
		assert.Equal(t, "1 bug", tile.Message)
		assert.Equal(t, []string{"2"}, tile.Metrics.Values)
		assert.Equal(t, []coreModels.TileItem{
			{Label: "#2 Crash", Detail: "web · 1d", Tag: "bug"},
			{Label: "#1 Feature", Detail: "api · 9d"},
		}, tile.Items)
	}

	// Another bug label
	tile, err = newBoardUsecase(mockRepository).Issues(&models.IssuesListParams{Owner: "acme", BugLabel: "defect"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Equal(t, "0 bugs", tile.Message)
	}
}

func TestIssues_Error(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(nil, errors.New("boom"))

	_, err := newBoardUsecase(mockRepository).Issues(&models.IssuesListParams{Owner: "acme"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load issues", err.Error())
	}
}

func TestActions(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return([]models.WorkflowRun{
		{ID: 4, Repository: "api", WorkflowID: 1, Workflow: "CI", Title: "fix: login", Status: "in_progress",
			CreatedAt: boardNow.Add(-3 * time.Minute), StartedAt: boardNow.Add(-2 * time.Minute)},
		{ID: 3, Repository: "api", WorkflowID: 1, Workflow: "CI", Status: "completed", Conclusion: "success",
			CreatedAt: boardNow.Add(-time.Hour), StartedAt: boardNow.Add(-time.Hour), UpdatedAt: boardNow.Add(-56 * time.Minute)},
		{ID: 2, Repository: "api", WorkflowID: 2, Workflow: "Deploy", Status: "queued", CreatedAt: boardNow.Add(-time.Minute)},
		{ID: 1, Repository: "api", WorkflowID: 3, Workflow: "Nightly", Status: "in_progress", CreatedAt: boardNow.Add(-5 * time.Minute)},
	}, nil)
	mockRepository.On("GetWorkflowRuns", "acme", "web").Return([]models.WorkflowRun{
		{ID: 9, Repository: "web", WorkflowID: 4, Workflow: "Lint", Title: "feat: home", Status: "completed", Conclusion: "failure",
			CreatedAt: boardNow.Add(-2 * time.Hour), UpdatedAt: boardNow.Add(-2 * time.Hour)},
		{ID: 8, Repository: "web", WorkflowID: 5, Workflow: "Test", Status: "completed", Conclusion: "success",
			CreatedAt: boardNow.Add(-3 * time.Hour), UpdatedAt: boardNow.Add(-3 * time.Hour)},
	}, nil)

	tile, err := newBoardUsecase(mockRepository).Actions(&models.ListParams{Owner: "acme", Limit: 4})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.FailedStatus, tile.Status)
		assert.Equal(t, []string{"2"}, tile.Metrics.Values)
		assert.Equal(t, []coreModels.TileItem{
			{Label: "api · fix: login", Detail: "2m / 4m", Status: coreModels.RunningStatus, Progress: ToInt(50)},
			{Label: "api · Nightly", Detail: "running", Status: coreModels.RunningStatus},
			{Label: "api · Deploy", Detail: "queued", Status: coreModels.QueuedStatus},
			{Label: "web · feat: home", Detail: "2h", Status: coreModels.FailedStatus},
		}, tile.Items)
	}
	// Archived and empty repositories are not read
	mockRepository.AssertNotCalled(t, "GetWorkflowRuns", "acme", "old")
	mockRepository.AssertNotCalled(t, "GetWorkflowRuns", "acme", "new")
}

// A run of an invalid workflow file is named after the file path: it is still the same workflow,
// so a newer run of the fixed file replaces it.
func TestActions_WorkflowNamedAfterItsFile(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return([]models.WorkflowRun{
		{ID: 2, Repository: "api", WorkflowID: 7, Workflow: "Hygiene", Title: "fix: hygiene", Status: "completed",
			Conclusion: "success", CreatedAt: boardNow.Add(-time.Hour), UpdatedAt: boardNow.Add(-time.Hour)},
		{ID: 1, Repository: "api", WorkflowID: 7, Workflow: ".github/workflows/hygiene.yml", Title: "feat: signer",
			Status: "completed", Conclusion: "failure", CreatedAt: boardNow.Add(-48 * time.Hour), UpdatedAt: boardNow.Add(-48 * time.Hour)},
	}, nil)
	mockRepository.On("GetWorkflowRuns", "acme", "web").Return([]models.WorkflowRun{}, nil)

	tile, err := newBoardUsecase(mockRepository).Actions(&models.ListParams{Owner: "acme", Limit: 5})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Equal(t, []coreModels.TileItem{
			{Label: "api · fix: hygiene", Detail: "1h", Status: coreModels.SuccessStatus},
		}, tile.Items)
	}
}

func TestActions_RepositoryErrors(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return(nil, &models.StatusError{StatusCode: 404})
	mockRepository.On("GetWorkflowRuns", "acme", "web").Return(nil, nil)

	// A repository without Actions is skipped
	tile, err := newBoardUsecase(mockRepository).Actions(&models.ListParams{Owner: "acme"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Empty(t, tile.Items)
	}

	// A rate limit stops the tile
	mockRepository = new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return(nil, &models.RateLimitError{Resource: "core", Until: boardNow})
	_, err = newBoardUsecase(mockRepository).Actions(&models.ListParams{Owner: "acme"})
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "GitHub rate limit reached")
	}

	mockRepository = new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(nil, errors.New("boom"))
	_, err = newBoardUsecase(mockRepository).Actions(&models.ListParams{Owner: "acme"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load repositories", err.Error())
	}
}

// A failure is kept for a minute: a token without the Actions permission does not query every repository
// on each refresh. A rate limit is not kept.
func TestActions_FailuresCached(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil).Once()
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return(nil, &models.StatusError{StatusCode: 403}).Once()
	mockRepository.On("GetWorkflowRuns", "acme", "web").
		Return(nil, &models.RateLimitError{Resource: "core", Until: boardNow}).Twice()

	gu := newBoardUsecase(mockRepository)
	for i := 0; i < 2; i++ {
		_, err := gu.Actions(&models.ListParams{Owner: "acme"})
		assert.Error(t, err)
	}
	mockRepository.AssertExpectations(t)

	// Retried after a minute
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil).Once()
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return([]models.WorkflowRun{}, nil).Once()
	mockRepository.On("GetWorkflowRuns", "acme", "web").Return([]models.WorkflowRun{}, nil).Once()
	gu.now = func() time.Time { return boardNow.Add(failureTTL) }
	_, err := gu.Actions(&models.ListParams{Owner: "acme"})
	assert.NoError(t, err)
	mockRepository.AssertExpectations(t)
}

func TestActions_BoundedRepositories(t *testing.T) {
	owner := &models.Owner{Organization: true}
	for i := 0; i < maxRunsRepositories+5; i++ {
		owner.Repositories = append(owner.Repositories, models.OwnerRepository{Name: string(rune('a'+i%26)) + time.Duration(i).String()})
	}
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(owner, nil)
	mockRepository.On("GetWorkflowRuns", "acme", mock.Anything).Return(nil, nil)

	_, err := newBoardUsecase(mockRepository).Actions(&models.ListParams{Owner: "acme"})
	assert.NoError(t, err)
	mockRepository.AssertNumberOfCalls(t, "GetWorkflowRuns", maxRunsRepositories)
}

func TestMilestones(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)

	tile, err := newBoardUsecase(mockRepository).Milestones(&models.ListParams{Owner: "acme"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.FailedStatus, tile.Status)
		assert.Equal(t, []string{"3"}, tile.Metrics.Values)
		assert.Equal(t, []coreModels.TileItem{
			{Label: "web · late", Detail: "1 day overdue · 0%", Status: coreModels.FailedStatus},
			{Label: "api · v2", Detail: "due in 2 days · 50%", Status: coreModels.WarningStatus},
			{Label: "api · later", Detail: "0%", Status: coreModels.SuccessStatus},
		}, tile.Items)
	}

	mockRepository = new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(nil, errors.New("boom"))
	_, err = newBoardUsecase(mockRepository).Milestones(&models.ListParams{Owner: "acme"})
	assert.Error(t, err)
}

func TestCommits(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)

	tile, err := newBoardUsecase(mockRepository).Commits(&models.ListParams{Owner: "acme", Limit: 2})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Equal(t, []coreModels.TileItem{
			{Label: "feat: home", Detail: "web · bob · 1h"},
			{Label: "fix: login", Detail: "api · alice · 2h"},
		}, tile.Items)
	}

	mockRepository = new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(nil, errors.New("boom"))
	_, err = newBoardUsecase(mockRepository).Commits(&models.ListParams{Owner: "acme"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load commits", err.Error())
	}
}

func TestReleases(t *testing.T) {
	owner := &models.Owner{Repositories: []models.OwnerRepository{
		{Name: "api", LatestRelease: &models.Release{Tag: "v2.1.0-rc.1", Date: boardNow.Add(-3 * time.Hour), Prerelease: true}},
		{Name: "web", LatestRelease: &models.Release{Tag: "v1.4.2", Date: boardNow.Add(-time.Hour)}},
		{Name: "cli", LatestRelease: &models.Release{Tag: "v0.9", Date: boardNow.AddDate(0, 0, -40)}},
		{Name: "old", Archived: true, LatestRelease: &models.Release{Tag: "v9", Date: boardNow}},
		{Name: "docs"},
	}}
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(owner, nil)

	tile, err := newBoardUsecase(mockRepository).Releases(&models.ListParams{Owner: "acme", Limit: 2})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Equal(t, []string{"3"}, tile.Metrics.Values)
		assert.Equal(t, []coreModels.TileItem{
			{Label: "web · v1.4.2", Detail: "1h"},
			{Label: "api · v2.1.0-rc.1", Detail: "3h", Tag: "pre-release"},
		}, tile.Items)
	}

	mockRepository = new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(nil, errors.New("boom"))
	_, err = newBoardUsecase(mockRepository).Releases(&models.ListParams{Owner: "acme"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load releases", err.Error())
	}
}

func TestRepository_RunningBuild(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return([]models.WorkflowRun{
		{ID: 5, Repository: "api", WorkflowID: 1, Workflow: "CI", Branch: "feature", HeadSHA: "zzz", Status: "completed", Conclusion: "failure",
			CreatedAt: boardNow.Add(-time.Minute)},
		{ID: 4, Repository: "api", WorkflowID: 1, Workflow: "CI", Branch: "main", HeadSHA: "new", Status: "in_progress",
			CreatedAt: boardNow.Add(-3 * time.Minute), StartedAt: boardNow.Add(-2 * time.Minute)},
		{ID: 3, Repository: "api", WorkflowID: 4, Workflow: "Lint", Branch: "main", HeadSHA: "new", Status: "completed", Conclusion: "success",
			CreatedAt: boardNow.Add(-3 * time.Minute), StartedAt: boardNow.Add(-3 * time.Minute), UpdatedAt: boardNow.Add(-2 * time.Minute)},
		{ID: 2, Repository: "api", WorkflowID: 1, Workflow: "CI", Branch: "main", HeadSHA: "old", Status: "completed", Conclusion: "success",
			CreatedAt: boardNow.Add(-time.Hour), StartedAt: boardNow.Add(-time.Hour), UpdatedAt: boardNow.Add(-50 * time.Minute)},
	}, nil)
	mockRepository.On("GetCommitActivity", "acme", "api").Return(commitWeeks(9, 9, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12), nil)
	mockRepository.On("SearchIssues", "org:acme is:issue is:open archived:false", maxSearchPages).Return([]models.Issue{
		{Repository: "api", Labels: []string{"bug"}}, {Repository: "web", Labels: []string{"bug"}}, {Repository: "api"},
	}, 3, nil)

	tile, err := newBoardUsecase(mockRepository).Repository(&models.RepositoryParams{Owner: "acme", Repository: "API"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.RunningStatus, tile.Status)
		assert.Equal(t, "api", tile.Label)
		assert.Equal(t, "main", *tile.Build.Branch)
		assert.Equal(t, coreModels.UnknownStatus, tile.Build.PreviousStatus)
		assert.Equal(t, boardNow.Add(-3*time.Minute), *tile.Build.StartedAt)
		assert.Equal(t, int64(180), *tile.Build.Duration)
		assert.Equal(t, int64(600), *tile.Build.EstimatedDuration)
		assert.Nil(t, tile.Build.FinishedAt)
		assert.Equal(t, []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"}, tile.Metrics.Values)
		assert.Equal(t, []coreModels.TileItem{
			{Label: "PR", Detail: "2"}, {Label: "Issues", Detail: "3"}, {Label: "Bugs", Detail: "1", Tag: "bug"},
		}, tile.Items)
		assert.Equal(t, "v2 · due in 2 days · 50%", tile.Message)
	}
}

func TestRepository_FinishedBuilds(t *testing.T) {
	runs := []models.WorkflowRun{
		{ID: 2, Repository: "api", WorkflowID: 1, Workflow: "CI", Branch: "main", HeadSHA: "b", Status: "completed", Conclusion: "failure",
			CreatedAt: boardNow.Add(-time.Hour), StartedAt: boardNow.Add(-time.Hour), UpdatedAt: boardNow.Add(-55 * time.Minute)},
	}
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return(runs, nil)
	mockRepository.On("GetCommitActivity", "acme", "api").Return(nil, errors.New("not ready"))
	mockRepository.On("SearchIssues", mock.Anything, maxSearchPages).Return(nil, 0, errors.New("boom"))

	gu := newBoardUsecase(mockRepository)
	tile, err := gu.Repository(&models.RepositoryParams{Owner: "acme", Repository: "api"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.FailedStatus, tile.Status)
		assert.Equal(t, boardNow.Add(-55*time.Minute), *tile.Build.FinishedAt)
		assert.Nil(t, tile.Metrics, "no activity line without statistics")
		assert.Equal(t, []coreModels.TileItem{{Label: "PR", Detail: "2"}, {Label: "Issues", Detail: "3"}}, tile.Items)
	}

	// The next build is compared with the previous one
	runs[0] = models.WorkflowRun{ID: 3, Repository: "api", WorkflowID: 1, Workflow: "CI", Branch: "main", HeadSHA: "c", Status: "completed",
		Conclusion: "success", CreatedAt: boardNow, StartedAt: boardNow, UpdatedAt: boardNow.Add(time.Minute)}
	gu.aggregates = teamboard.NewTTLCache()
	tile, err = gu.Repository(&models.RepositoryParams{Owner: "acme", Repository: "api"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Equal(t, coreModels.FailedStatus, tile.Build.PreviousStatus)
	}
}

func TestRepository_WithoutRuns(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return(nil, &models.StatusError{StatusCode: 404})
	mockRepository.On("GetWorkflowRuns", "acme", "web").Return([]models.WorkflowRun{{Branch: "other"}}, nil)
	mockRepository.On("GetCommitActivity", "acme", mock.Anything).Return([]models.CommitWeek{}, nil)
	mockRepository.On("SearchIssues", mock.Anything, maxSearchPages).Return(nil, 0, nil)

	// Checks of the head commit
	tile, err := newBoardUsecase(mockRepository).Repository(&models.RepositoryParams{Owner: "acme", Repository: "api"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.FailedStatus, tile.Status)
		assert.Equal(t, coreModels.UnknownStatus, tile.Build.PreviousStatus)
	}

	// No check at all
	tile, err = newBoardUsecase(mockRepository).Repository(&models.RepositoryParams{Owner: "acme", Repository: "web"})
	if assert.NoError(t, err) {
		assert.Equal(t, coreModels.SuccessStatus, tile.Status)
		assert.Equal(t, "late · 1 day overdue · 0%", tile.Message)
	}
}

// A milestone without due date nor issue has no detail: its title alone
func TestRepository_MilestoneWithoutDetail(t *testing.T) {
	owner := &models.Owner{Repositories: []models.OwnerRepository{
		{Name: "api", DefaultBranch: "main", Milestones: []models.Milestone{{Number: 1, Title: "v3"}}},
	}}
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(owner, nil)
	mockRepository.On("GetWorkflowRuns", "acme", "api").Return([]models.WorkflowRun{}, nil)
	mockRepository.On("GetCommitActivity", "acme", "api").Return([]models.CommitWeek{}, nil)
	mockRepository.On("SearchIssues", mock.Anything, maxSearchPages).Return(nil, 0, nil)

	tile, err := newBoardUsecase(mockRepository).Repository(&models.RepositoryParams{Owner: "acme", Repository: "api"})
	if assert.NoError(t, err) {
		assert.Equal(t, "v3", tile.Message)
	}
}

func TestRepository_Errors(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetOwner", "ghost").Return(nil, errors.New("boom"))

	_, err := newBoardUsecase(mockRepository).Repository(&models.RepositoryParams{Owner: "acme", Repository: "missing"})
	if assert.Error(t, err) {
		assert.Equal(t, "repository not found among the 100 most recently pushed", err.Error())
	}
	_, err = newBoardUsecase(mockRepository).Repository(&models.RepositoryParams{Owner: "ghost", Repository: "api"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load repository", err.Error())
	}
}

func TestRepositoriesGenerator(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil)
	mockRepository.On("GetOwner", "ghost").Return(nil, errors.New("boom"))

	gu := newBoardUsecase(mockRepository)
	tiles, err := gu.RepositoriesGenerator(&models.RepositoryGeneratorParams{Owner: "acme", BugLabel: "defect"})
	if assert.NoError(t, err) && assert.Len(t, tiles, 2) {
		assert.Equal(t, "api", tiles[0].Label)
		assert.Equal(t, &models.RepositoryParams{Owner: "acme", Repository: "web", BugLabel: "defect"}, tiles[1].Params)
	}

	_, err = gu.RepositoriesGenerator(&models.RepositoryGeneratorParams{Owner: "ghost"})
	assert.Error(t, err)
}

// commitWeeks returns weeks of commits, the commits of each week on its Monday
func commitWeeks(totals ...int) []models.CommitWeek {
	weeks := make([]models.CommitWeek, len(totals))
	for i, total := range totals {
		weeks[i].Days[1] = total
	}
	return weeks
}

func TestContributions_Organization(t *testing.T) {
	sunday := time.Date(boardNow.Year(), boardNow.Month(), boardNow.Day(), 0, 0, 0, 0, time.UTC).
		AddDate(0, 0, -int(boardNow.Weekday()))
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "acme").Return(boardOwner(), nil).Once()
	mockRepository.On("GetCommitActivity", "acme", "api").Return([]models.CommitWeek{
		{Start: sunday.AddDate(0, 0, -7), Days: [7]int{5}},
		{Start: sunday, Days: [7]int{1, 2}},
	}, nil).Once()
	mockRepository.On("GetCommitActivity", "acme", "web").Return([]models.CommitWeek{{Start: sunday, Days: [7]int{0, 3}}}, nil).Once()

	gu := newBoardUsecase(mockRepository)
	tile, err := gu.Contributions(&models.ContributionsParams{Organization: "acme", Weeks: 1})
	if assert.NoError(t, err) {
		assert.Equal(t, "acme", tile.Label)
		// Sunday, then Monday: the commits of both repositories
		assert.Equal(t, []string{"1", "5"}, tile.Metrics.Values[:2])
	}

	// Cached: no new request
	_, err = gu.Contributions(&models.ContributionsParams{Organization: "acme", Weeks: 1})
	assert.NoError(t, err)
	mockRepository.AssertExpectations(t)
	// Archived and empty repositories are not read
	mockRepository.AssertNotCalled(t, "GetCommitActivity", "acme", "old")
	mockRepository.AssertNotCalled(t, "GetCommitActivity", "acme", "new")
}

func TestContributions_OrganizationErrors(t *testing.T) {
	mockRepository := new(mocks.Repository)
	mockRepository.On("GetOwner", "ghost").Return(nil, errors.New("boom"))
	mockRepository.On("GetOwner", mock.Anything).Return(boardOwner(), nil)
	mockRepository.On("GetCommitActivity", "partial", "api").Return(nil, errors.New("not ready"))
	mockRepository.On("GetCommitActivity", "partial", "web").Return(commitWeeks(2), nil)
	mockRepository.On("GetCommitActivity", "solo", mock.Anything).Return(nil, errors.New("not ready"))
	mockRepository.On("GetCommitActivity", "busy", "api").Return(nil, &models.RateLimitError{Resource: "core", Until: boardNow})

	gu := newBoardUsecase(mockRepository)
	_, err := gu.Contributions(&models.ContributionsParams{Organization: "ghost"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load repositories", err.Error())
	}
	// A repository not computed yet is skipped
	_, err = gu.Contributions(&models.ContributionsParams{Organization: "partial"})
	assert.NoError(t, err)
	_, err = gu.Contributions(&models.ContributionsParams{Organization: "solo"})
	if assert.Error(t, err) {
		assert.Equal(t, "unable to load commit activity", err.Error())
	}
	// A rate limit stops the sum at once
	_, err = gu.Contributions(&models.ContributionsParams{Organization: "busy"})
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "GitHub rate limit reached")
	}
	mockRepository.AssertNotCalled(t, "GetCommitActivity", "busy", "web")
}

func TestParseWorkflowRun(t *testing.T) {
	for status, expected := range map[[2]string]coreModels.TileStatus{
		{"completed", "success"}:         coreModels.SuccessStatus,
		{"completed", "neutral"}:         coreModels.SuccessStatus,
		{"completed", "timed_out"}:       coreModels.FailedStatus,
		{"completed", "cancelled"}:       coreModels.CanceledStatus,
		{"completed", "action_required"}: coreModels.ActionRequiredStatus,
		{"completed", "skipped"}:         coreModels.DisabledStatus,
		{"completed", "stale"}:           coreModels.UnknownStatus,
		{"waiting", ""}:                  coreModels.QueuedStatus,
		{"other", ""}:                    coreModels.UnknownStatus,
	} {
		assert.Equal(t, expected, parseWorkflowRun(models.WorkflowRun{Status: status[0], Conclusion: status[1]}), status)
	}
}

func TestChecksStateStatus(t *testing.T) {
	assert.Equal(t, coreModels.FailedStatus, checksStateStatus("ERROR"))
	assert.Equal(t, coreModels.QueuedStatus, checksStateStatus("PENDING"))
	assert.Equal(t, coreModels.SuccessStatus, checksStateStatus("SUCCESS"))
	assert.Equal(t, coreModels.SuccessStatus, checksStateStatus(""))
}

func TestNextMilestone(t *testing.T) {
	assert.Nil(t, nextMilestone(nil))
	assert.Equal(t, "due", nextMilestone([]models.Milestone{
		{Number: 1, Title: "none"}, {Number: 2, Title: "due", DueOn: ToTime(boardNow)},
	}).Title)
}
