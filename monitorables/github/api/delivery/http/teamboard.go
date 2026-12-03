package http

import (
	"net/http"

	"github.com/monitoror/monitoror/internal/pkg/monitorable/delivery"
	"github.com/monitoror/monitoror/internal/pkg/monitorable/params"
	coreModels "github.com/monitoror/monitoror/models"
	"github.com/monitoror/monitoror/monitorables/github/api/models"

	"github.com/labstack/echo/v4"
)

// serveTile binds and validates the params, then returns the tile computed by load
func serveTile[P params.Validator](c echo.Context, p P, load func(P) (*coreModels.Tile, error)) error {
	if err := delivery.BindAndValidateParams(c, p); err != nil {
		return err
	}

	tile, err := load(p)
	if err != nil {
		return err
	}

	return c.JSON(http.StatusOK, tile)
}

func (h *GithubDelivery) GetPullRequests(c echo.Context) error {
	return serveTile(c, &models.ListParams{}, h.githubUsecase.PullRequests)
}

func (h *GithubDelivery) GetIssues(c echo.Context) error {
	return serveTile(c, &models.IssuesListParams{}, h.githubUsecase.Issues)
}

func (h *GithubDelivery) GetActions(c echo.Context) error {
	return serveTile(c, &models.ListParams{}, h.githubUsecase.Actions)
}

func (h *GithubDelivery) GetMilestones(c echo.Context) error {
	return serveTile(c, &models.ListParams{}, h.githubUsecase.Milestones)
}

func (h *GithubDelivery) GetCommits(c echo.Context) error {
	return serveTile(c, &models.ListParams{}, h.githubUsecase.Commits)
}

func (h *GithubDelivery) GetReleases(c echo.Context) error {
	return serveTile(c, &models.ListParams{}, h.githubUsecase.Releases)
}

func (h *GithubDelivery) GetRepository(c echo.Context) error {
	return serveTile(c, &models.RepositoryParams{}, h.githubUsecase.Repository)
}
