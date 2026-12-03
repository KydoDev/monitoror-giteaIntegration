package models

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTeamBoardParams_Validate(t *testing.T) {
	assert.Empty(t, (&ListParams{Owner: "acme-team_1.0"}).Validate())
	assert.Len(t, (&ListParams{Owner: ".."}).Validate(), 1)
	assert.Len(t, (&IssuesListParams{Owner: "acme is:pr"}).Validate(), 1, "no search qualifier through the owner")
	assert.Len(t, (&RepositoryGeneratorParams{Owner: "."}).Validate(), 1)
	assert.Empty(t, (&RepositoryParams{Owner: "acme", Repository: "shop"}).Validate())
	assert.Len(t, (&RepositoryParams{Owner: "a/b", Repository: ".."}).Validate(), 2)
	assert.Empty(t, (&RepositoryParams{}).Validate(), "empty names are left to the required tags")
}

func TestTeamBoardParams_String(t *testing.T) {
	assert.Equal(t, "LIST-acme-5", fmt.Sprint(&ListParams{Owner: "acme", Limit: 5}))
	assert.Equal(t, "ISSUES-acme-0-defect", fmt.Sprint(&IssuesListParams{Owner: "acme", BugLabel: "defect"}))
	assert.Equal(t, "REPOSITORY-acme-api-", fmt.Sprint(&RepositoryParams{Owner: "acme", Repository: "api"}))
}

func TestStatusError(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", &StatusError{StatusCode: 404, Body: "Not Found"})
	assert.True(t, IsNotFound(err))
	assert.False(t, IsNotFound(&StatusError{StatusCode: 500}))
	assert.Equal(t, "wrapped: github returned status 404: Not Found", err.Error())
}
