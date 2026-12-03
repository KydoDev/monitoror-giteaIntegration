//go:generate mockery --name Usecase

package api

import (
	uiConfigModels "github.com/monitoror/monitoror/api/config/models"
	coreModels "github.com/monitoror/monitoror/models"
	"github.com/monitoror/monitoror/monitorables/github/api/models"
)

const (
	GithubCountTileType         coreModels.TileType = "GITHUB-COUNT"
	GithubChecksTileType        coreModels.TileType = "GITHUB-CHECKS"
	GithubPullRequestTileType   coreModels.TileType = "GITHUB-PULLREQUEST"
	GithubContributionsTileType coreModels.TileType = "GITHUB-CONTRIBUTIONS"

	// Team board tiles: owner-wide lists and repository summary
	GithubPullRequestsTileType coreModels.TileType = "GITHUB-PULLREQUESTS"
	GithubIssuesTileType       coreModels.TileType = "GITHUB-ISSUES"
	GithubActionsTileType      coreModels.TileType = "GITHUB-ACTIONS"
	GithubMilestonesTileType   coreModels.TileType = "GITHUB-MILESTONES"
	GithubCommitsTileType      coreModels.TileType = "GITHUB-COMMITS"
	GithubReleasesTileType     coreModels.TileType = "GITHUB-RELEASES"
	GithubRepositoryTileType   coreModels.TileType = "GITHUB-REPOSITORY"
)

type (
	Usecase interface {
		Count(params *models.CountParams) (*coreModels.Tile, error)
		Checks(params *models.ChecksParams) (*coreModels.Tile, error)
		PullRequest(params *models.PullRequestParams) (*coreModels.Tile, error)
		Contributions(params *models.ContributionsParams) (*coreModels.Tile, error)

		PullRequests(params *models.ListParams) (*coreModels.Tile, error)
		Issues(params *models.IssuesListParams) (*coreModels.Tile, error)
		Actions(params *models.ListParams) (*coreModels.Tile, error)
		Milestones(params *models.ListParams) (*coreModels.Tile, error)
		Commits(params *models.ListParams) (*coreModels.Tile, error)
		Releases(params *models.ListParams) (*coreModels.Tile, error)
		Repository(params *models.RepositoryParams) (*coreModels.Tile, error)

		PullRequestsGenerator(params interface{}) ([]uiConfigModels.GeneratedTile, error)
		RepositoriesGenerator(params interface{}) ([]uiConfigModels.GeneratedTile, error)
	}
)
