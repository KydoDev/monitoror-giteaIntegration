//go:build !faker

package usecase

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	uiConfigModels "github.com/monitoror/monitoror/api/config/models"
	coreModels "github.com/monitoror/monitoror/models"
	"github.com/monitoror/monitoror/monitorables/github/api"
	"github.com/monitoror/monitoror/monitorables/github/api/models"
	"github.com/monitoror/monitoror/pkg/teamboard"

	"github.com/AlekSi/pointer"
)

// The team board tiles read GitHub through a few shared, cached requests, sized for the github.com rate limits
// (5000 requests an hour, 30 searches a minute) with a wallboard refreshing every 10 seconds:
// - the owner snapshot (one GraphQL query): repositories, open counts, milestones, latest commits;
// - two searches: open pull requests and open issues of the owner;
// - the workflow runs of each repository (no owner-wide endpoint), for the 30 most recently pushed ones;
// - the weekly commit statistics of each repository and the contributions calendars, read rarely.
const (
	defaultListLimit = 5
	defaultBugLabel  = "bug"

	// activityWeeks is the period of the commit activity line of a repository
	activityWeeks = 12

	// milestoneWarningDays is the number of days before the due date of a milestone with open issues
	// from which the milestone is shown as a warning
	milestoneWarningDays = 3

	ownerTTL  = time.Minute
	searchTTL = time.Minute
	runsTTL   = time.Minute
	statsTTL  = 15 * time.Minute
	// failureTTL keeps a failed load, so a tile that keeps failing (unknown owner, token without the Actions
	// permission) does not send its requests again on every refresh
	failureTTL = time.Minute

	// maxRunsRepositories bounds the repositories whose runs are read, most recently pushed first
	maxRunsRepositories = 30
	// maxSearchPages bounds the pages of 100 issues or pull requests read by a search
	maxSearchPages = 3
)

// PullRequests lists the open pull requests of every repository of an owner, oldest first.
func (gu *githubUsecase) PullRequests(params *models.ListParams) (*coreModels.Tile, error) {
	tile := coreModels.NewTile(api.GithubPullRequestsTileType).WithMetrics(coreModels.NumberUnit)
	tile.Label = "Pull requests"

	pullRequests, total, err := gu.searchIssues(params.Owner, "pr")
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "unable to load pull requests")}
	}

	now := gu.now()
	tile.Status = coreModels.SuccessStatus
	tile.Metrics.Values = []string{strconv.Itoa(total)}
	for _, pullRequest := range firstIssues(pullRequests, params.Limit) {
		tile.Items = append(tile.Items, coreModels.TileItem{
			Label:  fmt.Sprintf("#%d %s", pullRequest.Number, pullRequest.Title),
			Detail: fmt.Sprintf("%s · %s", pullRequest.Repository, teamboard.HumanizeAge(now, pullRequest.CreatedAt)),
		})
	}

	return tile, nil
}

// Issues lists the open issues of every repository of an owner: bugs first, then the others, oldest first.
func (gu *githubUsecase) Issues(params *models.IssuesListParams) (*coreModels.Tile, error) {
	tile := coreModels.NewTile(api.GithubIssuesTileType).WithMetrics(coreModels.NumberUnit)
	tile.Label = "Issues"

	issues, total, err := gu.searchIssues(params.Owner, "issue")
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "unable to load issues")}
	}

	bugLabel := teamboard.DefaultOr(params.BugLabel, defaultBugLabel)
	var bugs, others []models.Issue
	for _, issue := range issues {
		if teamboard.HasLabel(issue.Labels, bugLabel) {
			bugs = append(bugs, issue)
		} else {
			others = append(others, issue)
		}
	}

	now := gu.now()
	tile.Status = coreModels.SuccessStatus
	if len(bugs) > 0 {
		tile.Status = coreModels.WarningStatus
	}
	tile.Message = teamboard.Pluralize(len(bugs), "bug")
	tile.Metrics.Values = []string{strconv.Itoa(total)}
	for _, issue := range firstIssues(append(bugs, others...), params.Limit) {
		item := coreModels.TileItem{
			Label:  fmt.Sprintf("#%d %s", issue.Number, issue.Title),
			Detail: fmt.Sprintf("%s · %s", issue.Repository, teamboard.HumanizeAge(now, issue.CreatedAt)),
		}
		if teamboard.HasLabel(issue.Labels, bugLabel) {
			item.Tag = "bug"
		}
		tile.Items = append(tile.Items, item)
	}

	return tile, nil
}

// Actions lists the latest run of each workflow of the most recently pushed repositories of an owner:
// running runs first with their progress, then queued and failed runs, then the others, newest first.
func (gu *githubUsecase) Actions(params *models.ListParams) (*coreModels.Tile, error) {
	tile := coreModels.NewTile(api.GithubActionsTileType).WithMetrics(coreModels.NumberUnit)
	tile.Label = "Actions"

	owner, err := gu.owner(params.Owner)
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "unable to load repositories")}
	}

	var runs []models.WorkflowRun
	read := 0
	for _, repository := range owner.Repositories {
		if repository.Archived || repository.Empty {
			continue
		}
		if read == maxRunsRepositories {
			break
		}
		read++

		repositoryRuns, err := gu.repositoryRuns(params.Owner, repository.Name)
		if err != nil {
			var rateLimitError *models.RateLimitError
			if errors.As(err, &rateLimitError) {
				return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "")}
			}
			continue
		}
		runs = append(runs, repositoryRuns...)
	}

	// Latest run of each workflow of each repository
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].CreatedAt.After(runs[j].CreatedAt) })
	var latest []models.WorkflowRun
	seen := make(map[string]bool)
	for _, run := range runs {
		key := fmt.Sprintf("%s/%d", run.Repository, run.WorkflowID)
		if !seen[key] {
			seen[key] = true
			latest = append(latest, run)
		}
	}

	rank := func(run models.WorkflowRun) int {
		switch parseWorkflowRun(run) {
		case coreModels.RunningStatus:
			return 0
		case coreModels.QueuedStatus:
			return 1
		case coreModels.FailedStatus:
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(latest, func(i, j int) bool { return rank(latest[i]) < rank(latest[j]) })

	now := gu.now()
	running := 0
	tile.Status = coreModels.SuccessStatus
	for i, run := range latest {
		status := parseWorkflowRun(run)
		switch status {
		case coreModels.RunningStatus:
			running++
		case coreModels.FailedStatus:
			tile.Status = coreModels.FailedStatus
		}

		if i >= limitOr(params.Limit) {
			continue
		}

		item := coreModels.TileItem{
			Label:  fmt.Sprintf("%s · %s", run.Repository, teamboard.DefaultOr(run.Title, run.Workflow)),
			Status: status,
		}
		switch status {
		case coreModels.RunningStatus:
			if run.StartedAt.IsZero() {
				item.Detail = "running"
				break
			}
			elapsed := now.Sub(run.StartedAt)
			if elapsed < 0 {
				elapsed = 0
			}
			item.Detail = teamboard.HumanizeDuration(elapsed)
			if estimate := estimateWorkflowDuration(runs, run); estimate != nil {
				item.Progress = pointer.ToInt(int(elapsed * 100 / *estimate))
				item.Detail = fmt.Sprintf("%s / %s", teamboard.HumanizeDuration(elapsed), teamboard.HumanizeDuration(*estimate))
			}
		case coreModels.QueuedStatus:
			item.Detail = "queued"
		default:
			item.Detail = teamboard.HumanizeAge(now, run.UpdatedAt)
		}
		tile.Items = append(tile.Items, item)
	}
	tile.Metrics.Values = []string{strconv.Itoa(running)}

	return tile, nil
}

// Milestones lists the open milestones of every repository of an owner, due first.
func (gu *githubUsecase) Milestones(params *models.ListParams) (*coreModels.Tile, error) {
	tile := coreModels.NewTile(api.GithubMilestonesTileType).WithMetrics(coreModels.NumberUnit)
	tile.Label = "Milestones"

	owner, err := gu.owner(params.Owner)
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "unable to load repositories")}
	}

	type repositoryMilestone struct {
		repository string
		milestone  models.Milestone
	}
	var milestones []repositoryMilestone
	for _, repository := range owner.Repositories {
		if repository.Archived {
			continue
		}
		for _, milestone := range repository.Milestones {
			milestones = append(milestones, repositoryMilestone{repository.Name, milestone})
		}
	}
	sort.SliceStable(milestones, func(i, j int) bool {
		return milestoneBefore(milestones[i].milestone, milestones[j].milestone)
	})

	now := gu.now()
	tile.Status = coreModels.SuccessStatus
	tile.Metrics.Values = []string{strconv.Itoa(len(milestones))}
	for i, m := range milestones {
		status := milestoneStatus(now, m.milestone)
		tile.Status = worstStatus(tile.Status, status)

		if i < limitOr(params.Limit) {
			tile.Items = append(tile.Items, coreModels.TileItem{
				Label:  fmt.Sprintf("%s · %s", m.repository, m.milestone.Title),
				Detail: milestoneDetail(now, m.milestone),
				Status: status,
			})
		}
	}

	return tile, nil
}

// Commits lists the latest commits of the default branches of the repositories of an owner.
func (gu *githubUsecase) Commits(params *models.ListParams) (*coreModels.Tile, error) {
	tile := coreModels.NewTile(api.GithubCommitsTileType)
	tile.Label = "Latest commits"

	owner, err := gu.owner(params.Owner)
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "unable to load commits")}
	}

	type repositoryCommit struct {
		repository string
		commit     models.BranchCommit
	}
	var commits []repositoryCommit
	for _, repository := range owner.Repositories {
		if repository.Archived {
			continue
		}
		for _, commit := range repository.Commits {
			commits = append(commits, repositoryCommit{repository.Name, commit})
		}
	}
	sort.SliceStable(commits, func(i, j int) bool { return commits[i].commit.Date.After(commits[j].commit.Date) })

	now := gu.now()
	tile.Status = coreModels.SuccessStatus
	for i, c := range commits {
		if i == limitOr(params.Limit) {
			break
		}
		tile.Items = append(tile.Items, coreModels.TileItem{
			Label:  c.commit.Message,
			Detail: fmt.Sprintf("%s · %s · %s", c.repository, c.commit.Author, teamboard.HumanizeAge(now, c.commit.Date)),
		})
	}

	return tile, nil
}

// Releases lists the latest release (or tag) of each repository, newest first
func (gu *githubUsecase) Releases(params *models.ListParams) (*coreModels.Tile, error) {
	tile := coreModels.NewTile(api.GithubReleasesTileType).WithMetrics(coreModels.NumberUnit)
	tile.Label = "Releases"

	owner, err := gu.owner(params.Owner)
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "unable to load releases")}
	}

	type repositoryRelease struct {
		repository string
		release    models.Release
	}
	var releases []repositoryRelease
	for _, repository := range owner.Repositories {
		if repository.Archived || repository.LatestRelease == nil {
			continue
		}
		releases = append(releases, repositoryRelease{repository.Name, *repository.LatestRelease})
	}
	sort.SliceStable(releases, func(i, j int) bool { return releases[i].release.Date.After(releases[j].release.Date) })

	now := gu.now()
	tile.Status = coreModels.SuccessStatus
	tile.Metrics.Values = []string{strconv.Itoa(len(releases))}
	for i, r := range releases {
		if i == limitOr(params.Limit) {
			break
		}
		item := coreModels.TileItem{
			Label:  fmt.Sprintf("%s · %s", r.repository, r.release.Tag),
			Detail: teamboard.HumanizeAge(now, r.release.Date),
		}
		if r.release.Prerelease {
			item.Tag = "pre-release"
		}
		tile.Items = append(tile.Items, item)
	}

	return tile, nil
}

// Repository sums up a repository: build status of the default branch (from its workflow runs),
// commit activity of the last weeks, open pull requests, issues and bugs, next milestone.
func (gu *githubUsecase) Repository(params *models.RepositoryParams) (*coreModels.Tile, error) {
	tile := coreModels.NewTile(api.GithubRepositoryTileType).WithBuild()
	tile.Label = params.Repository

	owner, err := gu.owner(params.Owner)
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Tile: tile, Message: errorMessage(err, "unable to load repository")}
	}
	var repository *models.OwnerRepository
	for i := range owner.Repositories {
		if strings.EqualFold(owner.Repositories[i].Name, params.Repository) {
			repository = &owner.Repositories[i]
			break
		}
	}
	if repository == nil {
		return nil, &coreModels.MonitororError{Tile: tile, Message: "repository not found among the 100 most recently pushed"}
	}
	tile.Label = repository.Name
	tile.Build.Branch = pointer.ToString(repository.DefaultBranch)

	now := gu.now()

	// Build: workflow runs of the default branch, or the checks of its head commit without runs
	runs, err := gu.repositoryRuns(params.Owner, repository.Name)
	if err != nil || !gu.computeRunsBuild(tile, runs, repository.DefaultBranch, params.Owner+"/"+repository.Name, now) {
		tile.Status = checksStateStatus(repository.ChecksState)
		tile.Build.PreviousStatus = coreModels.UnknownStatus
	}

	// Commit activity, read rarely: GitHub computes it in the background
	if weeks, err := gu.commitActivity(params.Owner, repository.Name); err == nil && len(weeks) > 0 {
		if len(weeks) > activityWeeks {
			weeks = weeks[len(weeks)-activityWeeks:]
		}
		tile.WithMetrics(coreModels.NumberUnit)
		for _, week := range weeks {
			total := 0
			for _, count := range week.Days {
				total += count
			}
			tile.Metrics.Values = append(tile.Metrics.Values, strconv.Itoa(total))
		}
	}

	tile.Items = append(tile.Items,
		coreModels.TileItem{Label: "PR", Detail: strconv.Itoa(repository.OpenPullRequests)},
		coreModels.TileItem{Label: "Issues", Detail: strconv.Itoa(repository.OpenIssues)},
	)
	if issues, _, err := gu.searchIssues(params.Owner, "issue"); err == nil {
		bugLabel := teamboard.DefaultOr(params.BugLabel, defaultBugLabel)
		bugs := 0
		for _, issue := range issues {
			if strings.EqualFold(issue.Repository, repository.Name) && teamboard.HasLabel(issue.Labels, bugLabel) {
				bugs++
			}
		}
		if bugs > 0 {
			tile.Items = append(tile.Items, coreModels.TileItem{Label: "Bugs", Detail: strconv.Itoa(bugs), Tag: "bug"})
		}
	}

	if milestone := nextMilestone(repository.Milestones); milestone != nil {
		tile.Message = fmt.Sprintf("%s · %s", milestone.Title, milestoneDetail(now, *milestone))
	}

	return tile, nil
}

// RepositoriesGenerator generates one repository tile per repository of an owner, archived and empty ones excluded.
func (gu *githubUsecase) RepositoriesGenerator(params interface{}) ([]uiConfigModels.GeneratedTile, error) {
	generatorParams := params.(*models.RepositoryGeneratorParams)

	owner, err := gu.owner(generatorParams.Owner)
	if err != nil {
		return nil, &coreModels.MonitororError{Err: err, Message: errorMessage(err, "unable to load repositories")}
	}

	var results []uiConfigModels.GeneratedTile
	for _, repository := range owner.Repositories {
		if repository.Archived || repository.Empty {
			continue
		}

		results = append(results, uiConfigModels.GeneratedTile{
			Label: repository.Name,
			Params: &models.RepositoryParams{
				Owner:      generatorParams.Owner,
				Repository: repository.Name,
				BugLabel:   generatorParams.BugLabel,
			},
		})
	}

	return results, nil
}

// computeRunsBuild sets the build of tile from the latest run of each workflow on the head commit of branch.
// It returns false when branch has no run.
func (gu *githubUsecase) computeRunsBuild(tile *coreModels.Tile, runs []models.WorkflowRun, branch, key string, now time.Time) bool {
	var branchRuns []models.WorkflowRun
	for _, run := range runs {
		if run.Branch == branch {
			branchRuns = append(branchRuns, run)
		}
	}
	if len(branchRuns) == 0 {
		return false
	}
	sort.SliceStable(branchRuns, func(i, j int) bool { return branchRuns[i].CreatedAt.After(branchRuns[j].CreatedAt) })

	headSHA := branchRuns[0].HeadSHA
	var buildRuns []models.WorkflowRun
	workflows := make(map[int64]bool)
	for _, run := range branchRuns {
		if run.HeadSHA == headSHA && !workflows[run.WorkflowID] {
			workflows[run.WorkflowID] = true
			buildRuns = append(buildRuns, run)
		}
	}

	var startedAt, finishedAt time.Time
	tile.Status = coreModels.UnknownStatus
	for _, run := range buildRuns {
		status := parseWorkflowRun(run)
		if orderedTileStatus[status] < orderedTileStatus[tile.Status] {
			tile.Status = status
		}
		if !run.StartedAt.IsZero() && (startedAt.IsZero() || run.StartedAt.Before(startedAt)) {
			startedAt = run.StartedAt
		}
		if run.UpdatedAt.After(finishedAt) {
			finishedAt = run.UpdatedAt
		}
	}

	tile.Build.PreviousStatus = coreModels.UnknownStatus
	if previousStatus := gu.buildsCache.GetPreviousStatus(key, headSHA); previousStatus != nil {
		tile.Build.PreviousStatus = *previousStatus
	}
	if !startedAt.IsZero() {
		tile.Build.StartedAt = pointer.ToTime(startedAt)
	}

	switch tile.Status {
	case coreModels.RunningStatus:
		if startedAt.IsZero() {
			break
		}
		tile.Build.Duration = pointer.ToInt64(int64(now.Sub(startedAt).Seconds()))
		tile.Build.EstimatedDuration = pointer.ToInt64(0)
		if estimate := gu.buildsCache.GetEstimatedDuration(key); estimate != nil {
			tile.Build.EstimatedDuration = pointer.ToInt64(int64(estimate.Seconds()))
		} else {
			// Without history in cache (e.g. after a restart), estimate the duration from previous runs
			for _, run := range buildRuns {
				if estimate := estimateWorkflowDuration(runs, run); estimate != nil && int64(estimate.Seconds()) > *tile.Build.EstimatedDuration {
					tile.Build.EstimatedDuration = pointer.ToInt64(int64(estimate.Seconds()))
				}
			}
		}
	case coreModels.QueuedStatus:
	default:
		tile.Build.FinishedAt = pointer.ToTime(finishedAt)
		if !startedAt.IsZero() && (tile.Status == coreModels.SuccessStatus || tile.Status == coreModels.FailedStatus) {
			gu.buildsCache.Add(key, headSHA, tile.Status, finishedAt.Sub(startedAt))
		}
	}

	return true
}

// owner returns the snapshot of an owner, cached for a minute
func (gu *githubUsecase) owner(owner string) (*models.Owner, error) {
	value, err := gu.aggregates.Get(teamboard.CacheKey("owner", owner), ownerTTL, gu.now(), func() (interface{}, error) {
		snapshot, err := gu.repository.GetOwner(owner)
		if err != nil {
			return nil, cacheFailure(err)
		}
		return snapshot, nil
	})
	if err != nil {
		return nil, err
	}
	return value.(*models.Owner), nil
}

// searchIssues returns a copy (callers sort it) of the open issues ("issue") or pull requests ("pr") of the
// non-archived repositories of an owner, oldest first, with their total count, cached for a minute
func (gu *githubUsecase) searchIssues(owner, kind string) ([]models.Issue, int, error) {
	type searchResult struct {
		issues []models.Issue
		total  int
	}

	value, err := gu.aggregates.Get(teamboard.CacheKey("search", owner, kind), searchTTL, gu.now(), func() (interface{}, error) {
		snapshot, err := gu.owner(owner)
		if err != nil {
			return nil, cacheFailure(err)
		}
		qualifier := "user"
		if snapshot.Organization {
			qualifier = "org"
		}

		query := fmt.Sprintf("%s:%s is:%s is:open archived:false", qualifier, owner, kind)
		issues, total, err := gu.repository.SearchIssues(query, maxSearchPages)
		if err != nil {
			return nil, cacheFailure(err)
		}
		return searchResult{issues, total}, nil
	})
	if err != nil {
		return nil, 0, err
	}

	result := value.(searchResult)
	return append([]models.Issue(nil), result.issues...), result.total, nil
}

// repositoryRuns returns the latest workflow runs of a repository, cached for a minute
func (gu *githubUsecase) repositoryRuns(owner, repository string) ([]models.WorkflowRun, error) {
	value, err := gu.aggregates.Get(teamboard.CacheKey("runs", owner, repository), runsTTL, gu.now(), func() (interface{}, error) {
		runs, err := gu.repository.GetWorkflowRuns(owner, repository)
		if err != nil {
			return nil, cacheFailure(err)
		}
		return runs, nil
	})
	if err != nil {
		return nil, err
	}
	return value.([]models.WorkflowRun), nil
}

// commitActivity returns the commits of each day of the last 52 weeks of a repository, cached for a while
func (gu *githubUsecase) commitActivity(owner, repository string) ([]models.CommitWeek, error) {
	value, err := gu.aggregates.Get(teamboard.CacheKey("stats", owner, repository), statsTTL, gu.now(), func() (interface{}, error) {
		weeks, err := gu.repository.GetCommitActivity(owner, repository)
		if err != nil {
			return nil, cacheFailure(err)
		}
		return weeks, nil
	})
	if err != nil {
		return nil, err
	}
	return value.([]models.CommitWeek), nil
}

// organizationContributions sums the commits of each day of the repositories of an organization: the
// contributions calendars of its members cannot tell their contributions to its private repositories.
// Repositories whose activity cannot be read (GitHub computes it in the background) are skipped;
// it fails when all fail, and as soon as a rate limit is reached.
func (gu *githubUsecase) organizationContributions(organization string) ([]models.Contribution, error) {
	snapshot, err := gu.owner(organization)
	if err != nil {
		return nil, &messageError{message: errorMessage(err, "unable to load repositories"), err: err}
	}

	items := []models.Contribution{}
	var lastErr error
	loaded := 0
	for _, repository := range snapshot.Repositories {
		if repository.Archived || repository.Empty {
			continue
		}
		weeks, err := gu.commitActivity(organization, repository.Name)
		if err != nil {
			var rateLimitError *models.RateLimitError
			if errors.As(err, &rateLimitError) {
				return nil, &messageError{message: errorMessage(err, ""), err: err}
			}
			lastErr = err
			continue
		}
		loaded++
		for _, week := range weeks {
			for i, count := range week.Days {
				if count > 0 {
					items = append(items, models.Contribution{Date: week.Start.AddDate(0, 0, i).Format("2006-01-02"), Count: count})
				}
			}
		}
	}
	if loaded == 0 && lastErr != nil {
		return nil, &messageError{message: errorMessage(lastErr, "unable to load commit activity"), err: lastErr}
	}

	return items, nil
}

// cacheFailure makes the aggregates cache keep err for failureTTL. Rate limits are not kept:
// the repository sends no request while they last, and the tile shows when it retries.
func cacheFailure(err error) error {
	var rateLimitError *models.RateLimitError
	if errors.As(err, &rateLimitError) {
		return err
	}
	return teamboard.CacheError(err, failureTTL)
}

// messageError carries the message of the error tile and the cause
type messageError struct {
	message string
	err     error
}

func (e *messageError) Error() string { return e.message }
func (e *messageError) Unwrap() error { return e.err }

// errorMessage returns the message of an error tile: the rate limit when one is reached, fallback otherwise
func errorMessage(err error, fallback string) string {
	var rateLimitError *models.RateLimitError
	if errors.As(err, &rateLimitError) {
		return fmt.Sprintf("GitHub rate limit reached, retrying at %s", rateLimitError.Until.Local().Format("15:04"))
	}
	return fallback
}

// parseWorkflowRun returns the tile status of a workflow run
func parseWorkflowRun(run models.WorkflowRun) coreModels.TileStatus {
	switch run.Status {
	case "completed":
		switch run.Conclusion {
		case "success", "neutral":
			return coreModels.SuccessStatus
		case "failure", "timed_out", "startup_failure":
			return coreModels.FailedStatus
		case "cancelled":
			return coreModels.CanceledStatus
		case "action_required":
			return coreModels.ActionRequiredStatus
		case "skipped":
			return coreModels.DisabledStatus
		}
	case "in_progress":
		return coreModels.RunningStatus
	case "queued", "waiting", "pending", "requested":
		return coreModels.QueuedStatus
	}

	return coreModels.UnknownStatus
}

// estimateWorkflowDuration averages the previous successful runs of the workflow of run, nil without history
func estimateWorkflowDuration(runs []models.WorkflowRun, run models.WorkflowRun) *time.Duration {
	var total time.Duration
	count := 0
	for _, r := range runs {
		if count == buildCacheSize {
			break
		}
		if r.ID == run.ID || r.Repository != run.Repository || r.WorkflowID != run.WorkflowID || r.Conclusion != "success" ||
			r.StartedAt.IsZero() || !r.UpdatedAt.After(r.StartedAt) {
			continue
		}
		total += r.UpdatedAt.Sub(r.StartedAt)
		count++
	}
	if count == 0 {
		return nil
	}
	average := total / time.Duration(count)
	return &average
}

// checksStateStatus converts the combined checks state of a commit; a commit without checks is a success
func checksStateStatus(state string) coreModels.TileStatus {
	switch state {
	case "FAILURE", "ERROR":
		return coreModels.FailedStatus
	case "PENDING", "EXPECTED":
		return coreModels.QueuedStatus
	}
	return coreModels.SuccessStatus
}

func nextMilestone(milestones []models.Milestone) *models.Milestone {
	if len(milestones) == 0 {
		return nil
	}

	sorted := make([]models.Milestone, len(milestones))
	copy(sorted, milestones)
	sort.Slice(sorted, func(i, j int) bool { return milestoneBefore(sorted[i], sorted[j]) })

	return &sorted[0]
}

// milestoneBefore orders milestones by due date; milestones without due date come last, oldest first
func milestoneBefore(a, b models.Milestone) bool {
	switch {
	case a.DueOn != nil && b.DueOn != nil && !a.DueOn.Equal(*b.DueOn):
		return a.DueOn.Before(*b.DueOn)
	case a.DueOn != nil && b.DueOn == nil:
		return true
	case a.DueOn == nil && b.DueOn != nil:
		return false
	}
	return a.Number < b.Number
}

func milestoneStatus(now time.Time, milestone models.Milestone) coreModels.TileStatus {
	if milestone.DueOn == nil || milestone.OpenIssues == 0 {
		return coreModels.SuccessStatus
	}
	days := teamboard.DaysUntil(now, *milestone.DueOn)
	switch {
	case days < 0:
		return coreModels.FailedStatus
	case days <= milestoneWarningDays:
		return coreModels.WarningStatus
	}
	return coreModels.SuccessStatus
}

func milestoneDetail(now time.Time, milestone models.Milestone) string {
	var parts []string
	if milestone.DueOn != nil {
		parts = append(parts, teamboard.HumanizeDue(teamboard.DaysUntil(now, *milestone.DueOn)))
	}
	if total := milestone.OpenIssues + milestone.ClosedIssues; total > 0 {
		parts = append(parts, fmt.Sprintf("%d%%", milestone.ClosedIssues*100/total))
	}
	return strings.Join(parts, " · ")
}

func worstStatus(current, candidate coreModels.TileStatus) coreModels.TileStatus {
	order := map[coreModels.TileStatus]int{coreModels.SuccessStatus: 0, coreModels.WarningStatus: 1, coreModels.FailedStatus: 2}
	if order[candidate] > order[current] {
		return candidate
	}
	return current
}

func firstIssues(issues []models.Issue, limit int) []models.Issue {
	if limit = limitOr(limit); len(issues) > limit {
		return issues[:limit]
	}
	return issues
}

func limitOr(limit int) int {
	if limit <= 0 {
		return defaultListLimit
	}
	return limit
}
