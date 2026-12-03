package models

import (
	"fmt"
	"regexp"

	"github.com/monitoror/monitoror/internal/pkg/monitorable/params"
	"github.com/monitoror/monitoror/internal/pkg/validator"
)

type (
	// ListParams are the params of the owner-wide list tiles (pull requests, actions, milestones, commits)
	ListParams struct {
		params.Default

		Owner string `json:"owner" query:"owner" validate:"required"`
		Limit int    `json:"limit,omitempty" query:"limit" validate:"omitempty,gte=1,lte=20"`
	}

	// IssuesListParams are the params of the owner-wide issues tile
	IssuesListParams struct {
		params.Default

		Owner    string `json:"owner" query:"owner" validate:"required"`
		Limit    int    `json:"limit,omitempty" query:"limit" validate:"omitempty,gte=1,lte=20"`
		BugLabel string `json:"bugLabel,omitempty" query:"bugLabel"`
	}

	// RepositoryParams are the params of the repository summary tile
	RepositoryParams struct {
		params.Default

		Owner      string `json:"owner" query:"owner" validate:"required"`
		Repository string `json:"repository" query:"repository" validate:"required"`
		BugLabel   string `json:"bugLabel,omitempty" query:"bugLabel"`
	}

	RepositoryGeneratorParams struct {
		params.Default

		Owner    string `json:"owner" query:"owner" validate:"required"`
		BugLabel string `json:"bugLabel,omitempty" query:"bugLabel"`
	}
)

// Used by cache as identifier
func (p *ListParams) String() string {
	return fmt.Sprintf("LIST-%s-%d", p.Owner, p.Limit)
}

// Used by cache as identifier
func (p *IssuesListParams) String() string {
	return fmt.Sprintf("ISSUES-%s-%d-%s", p.Owner, p.Limit, p.BugLabel)
}

// Used by cache as identifier
func (p *RepositoryParams) String() string {
	return fmt.Sprintf("REPOSITORY-%s-%s-%s", p.Owner, p.Repository, p.BugLabel)
}

// namePattern matches GitHub user, organization and repository names
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// validateNames rejects names that would change the path or the search query of the GitHub API request
// ("..", "/", spaces, qualifiers). Empty names are left to the required tags.
func validateNames(names map[string]string) []validator.Error {
	var errs []validator.Error
	for _, field := range []string{"Owner", "Repository", "User", "Organization"} {
		name, ok := names[field]
		if !ok || name == "" {
			continue
		}
		if name == "." || name == ".." || !namePattern.MatchString(name) {
			errs = append(errs, validator.NewDefaultError(field, "a GitHub name (letters, digits, '-', '_', '.')"))
		}
	}
	return errs
}

func (p *ListParams) Validate() []validator.Error {
	return validateNames(map[string]string{"Owner": p.Owner})
}

func (p *IssuesListParams) Validate() []validator.Error {
	return validateNames(map[string]string{"Owner": p.Owner})
}

func (p *RepositoryParams) Validate() []validator.Error {
	return validateNames(map[string]string{"Owner": p.Owner, "Repository": p.Repository})
}

func (p *RepositoryGeneratorParams) Validate() []validator.Error {
	return validateNames(map[string]string{"Owner": p.Owner})
}
