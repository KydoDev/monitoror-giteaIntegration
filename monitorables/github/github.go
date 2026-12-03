//go:build !faker

package github

import (
	"time"

	"github.com/monitoror/monitoror/api/config/versions"
	pkgMonitorable "github.com/monitoror/monitoror/internal/pkg/monitorable"
	coreModels "github.com/monitoror/monitoror/models"
	"github.com/monitoror/monitoror/monitorables/github/api"
	githubDelivery "github.com/monitoror/monitoror/monitorables/github/api/delivery/http"
	githubModels "github.com/monitoror/monitoror/monitorables/github/api/models"
	githubRepository "github.com/monitoror/monitoror/monitorables/github/api/repository"
	githubUsecase "github.com/monitoror/monitoror/monitorables/github/api/usecase"
	githubConfig "github.com/monitoror/monitoror/monitorables/github/config"
	"github.com/monitoror/monitoror/registry"
	"github.com/monitoror/monitoror/service/options"
	"github.com/monitoror/monitoror/store"
)

type Monitorable struct {
	store *store.Store

	config map[coreModels.VariantName]*githubConfig.Github

	// Config tile settings
	countTileEnabler            registry.TileEnabler
	checksTileEnabler           registry.TileEnabler
	pullRequestTileEnabler      registry.TileEnabler
	contributionsTileEnabler    registry.TileEnabler
	pullRequestGeneratorEnabler registry.GeneratorEnabler

	// Team board tiles
	pullRequestsTileEnabler    registry.TileEnabler
	issuesTileEnabler          registry.TileEnabler
	actionsTileEnabler         registry.TileEnabler
	milestonesTileEnabler      registry.TileEnabler
	commitsTileEnabler         registry.TileEnabler
	releasesTileEnabler        registry.TileEnabler
	repositoryTileEnabler      registry.TileEnabler
	repositoryGeneratorEnabler registry.GeneratorEnabler
}

func NewMonitorable(store *store.Store) *Monitorable {
	m := &Monitorable{}
	m.store = store
	m.config = make(map[coreModels.VariantName]*githubConfig.Github)

	// Load core config from env
	pkgMonitorable.LoadConfig(&m.config, githubConfig.Default)

	// Register Monitorable Tile in config manager
	m.countTileEnabler = store.Registry.RegisterTile(api.GithubCountTileType, versions.MinimalVersion, m.GetVariantsNames())
	m.checksTileEnabler = store.Registry.RegisterTile(api.GithubChecksTileType, versions.MinimalVersion, m.GetVariantsNames())
	m.pullRequestTileEnabler = store.Registry.RegisterTile(api.GithubPullRequestTileType, versions.MinimalVersion, m.GetVariantsNames())
	m.contributionsTileEnabler = store.Registry.RegisterTile(api.GithubContributionsTileType, versions.Version2001, m.GetVariantsNames())
	m.pullRequestGeneratorEnabler = store.Registry.RegisterGenerator(api.GithubPullRequestTileType, versions.MinimalVersion, m.GetVariantsNames())
	m.pullRequestsTileEnabler = store.Registry.RegisterTile(api.GithubPullRequestsTileType, versions.Version2001, m.GetVariantsNames())
	m.issuesTileEnabler = store.Registry.RegisterTile(api.GithubIssuesTileType, versions.Version2001, m.GetVariantsNames())
	m.actionsTileEnabler = store.Registry.RegisterTile(api.GithubActionsTileType, versions.Version2001, m.GetVariantsNames())
	m.milestonesTileEnabler = store.Registry.RegisterTile(api.GithubMilestonesTileType, versions.Version2001, m.GetVariantsNames())
	m.commitsTileEnabler = store.Registry.RegisterTile(api.GithubCommitsTileType, versions.Version2001, m.GetVariantsNames())
	m.releasesTileEnabler = store.Registry.RegisterTile(api.GithubReleasesTileType, versions.Version2001, m.GetVariantsNames())
	m.repositoryTileEnabler = store.Registry.RegisterTile(api.GithubRepositoryTileType, versions.Version2001, m.GetVariantsNames())
	m.repositoryGeneratorEnabler = store.Registry.RegisterGenerator(api.GithubRepositoryTileType, versions.Version2001, m.GetVariantsNames())

	return m
}

func (m *Monitorable) GetDisplayName() string {
	return "GitHub"
}

func (m *Monitorable) GetVariantsNames() []coreModels.VariantName {
	return pkgMonitorable.GetVariantsNames(m.config)
}

func (m *Monitorable) Validate(variantName coreModels.VariantName) (bool, []error) {
	conf := m.config[variantName]

	// No configuration set
	if conf.URL == githubConfig.Default.URL && conf.Token == "" {
		return false, nil
	}

	// Validate Config
	if errors := pkgMonitorable.ValidateConfig(conf, variantName); errors != nil {
		return false, errors
	}

	return true, nil
}

func (m *Monitorable) Enable(variantName coreModels.VariantName) {
	conf := m.config[variantName]

	// Custom UpstreamCacheExpiration only for count because github has no-cache for this query and the rate limit is 30req/Hour
	countCacheExpiration := time.Millisecond * time.Duration(conf.CountCacheExpiration)

	repository := githubRepository.NewGithubRepository(conf)
	usecase := githubUsecase.NewGithubUsecase(repository)
	delivery := githubDelivery.NewGithubDelivery(usecase)

	// EnableTile route to echo
	routeGroup := m.store.MonitorableRouter.Group("/github", variantName)
	routeCount := routeGroup.GET("/count", delivery.GetCount, options.WithCustomCacheExpiration(countCacheExpiration))
	routeChecks := routeGroup.GET("/checks", delivery.GetChecks)
	routePullRequest := routeGroup.GET("/pullrequest", delivery.GetPullRequest)
	routeContributions := routeGroup.GET("/contributions", delivery.GetContributions)
	routePullRequests := routeGroup.GET("/pullrequests", delivery.GetPullRequests)
	routeIssues := routeGroup.GET("/issues", delivery.GetIssues)
	routeActions := routeGroup.GET("/actions", delivery.GetActions)
	routeMilestones := routeGroup.GET("/milestones", delivery.GetMilestones)
	routeCommits := routeGroup.GET("/commits", delivery.GetCommits)
	routeReleases := routeGroup.GET("/releases", delivery.GetReleases)
	routeRepository := routeGroup.GET("/repository", delivery.GetRepository)

	// EnableTile data for config hydration
	m.countTileEnabler.Enable(variantName, &githubModels.CountParams{}, routeCount.Path)
	m.checksTileEnabler.Enable(variantName, &githubModels.ChecksParams{}, routeChecks.Path)
	m.pullRequestTileEnabler.Enable(variantName, &githubModels.PullRequestParams{}, routePullRequest.Path)
	m.contributionsTileEnabler.Enable(variantName, &githubModels.ContributionsParams{}, routeContributions.Path)
	m.pullRequestGeneratorEnabler.Enable(variantName, &githubModels.PullRequestGeneratorParams{}, usecase.PullRequestsGenerator)
	m.pullRequestsTileEnabler.Enable(variantName, &githubModels.ListParams{}, routePullRequests.Path)
	m.issuesTileEnabler.Enable(variantName, &githubModels.IssuesListParams{}, routeIssues.Path)
	m.actionsTileEnabler.Enable(variantName, &githubModels.ListParams{}, routeActions.Path)
	m.milestonesTileEnabler.Enable(variantName, &githubModels.ListParams{}, routeMilestones.Path)
	m.commitsTileEnabler.Enable(variantName, &githubModels.ListParams{}, routeCommits.Path)
	m.releasesTileEnabler.Enable(variantName, &githubModels.ListParams{}, routeReleases.Path)
	m.repositoryTileEnabler.Enable(variantName, &githubModels.RepositoryParams{}, routeRepository.Path)
	m.repositoryGeneratorEnabler.Enable(variantName, &githubModels.RepositoryGeneratorParams{}, usecase.RepositoriesGenerator)
}
