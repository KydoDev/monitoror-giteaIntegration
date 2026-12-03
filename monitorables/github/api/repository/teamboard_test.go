package repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monitoror/monitoror/monitorables/github/api/models"

	"github.com/stretchr/testify/assert"
)

func TestRepository_GetOwner_Success(t *testing.T) {
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/graphql", r.URL.Path)
		var body struct {
			Query     string            `json:"query"`
			Variables map[string]string `json:"variables"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Contains(t, body.Query, "repositoryOwner")
		assert.Equal(t, map[string]string{"login": "acme"}, body.Variables)

		_, _ = fmt.Fprint(w, `{"data":{"repositoryOwner":{"__typename":"Organization","repositories":{"nodes":[
			{"name":"api","isArchived":false,"isEmpty":false,"pushedAt":"2026-11-20T10:00:00Z",
			 "pullRequests":{"totalCount":2},"issues":{"totalCount":5},
			 "milestones":{"nodes":[{"number":3,"title":"v2","dueOn":"2026-11-25T00:00:00Z","open":{"totalCount":1},"closed":{"totalCount":3}}]},
			 "defaultBranchRef":{"name":"main","target":{"statusCheckRollup":{"state":"FAILURE"},"history":{"nodes":[
				{"messageHeadline":"fix: login","committedDate":"2026-11-20T09:00:00Z","author":{"name":"Alice A","user":{"login":"alice"}}},
				{"messageHeadline":"docs","committedDate":"2026-11-19T09:00:00Z","author":{"name":"Bob","user":null}}]}}}},
			{"name":"empty","isArchived":true,"isEmpty":true,"pushedAt":"2026-01-01T00:00:00Z",
			 "pullRequests":{"totalCount":0},"issues":{"totalCount":0},"milestones":{"nodes":[]},"defaultBranchRef":null}
		]}}}}`)
	})

	owner, err := repository.GetOwner("acme")
	if assert.NoError(t, err) {
		due := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
		assert.True(t, owner.Organization)
		assert.Equal(t, []models.OwnerRepository{
			{
				Name: "api", PushedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC), DefaultBranch: "main",
				OpenPullRequests: 2, OpenIssues: 5, ChecksState: "FAILURE",
				Milestones: []models.Milestone{{Number: 3, Title: "v2", DueOn: &due, OpenIssues: 1, ClosedIssues: 3}},
				Commits: []models.BranchCommit{
					{Message: "fix: login", Author: "alice", Date: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)},
					{Message: "docs", Author: "Bob", Date: time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC)},
				},
			},
			{Name: "empty", Archived: true, Empty: true, PushedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		}, owner.Repositories)
	}
}

func TestRepository_GetOwner_Errors(t *testing.T) {
	for _, testcase := range []struct {
		status   int
		body     string
		expected string
	}{
		{status: http.StatusOK, body: `{"data":{"repositoryOwner":null}}`, expected: `github owner "acme" not found`},
		{status: http.StatusOK, body: `{"data":null,"errors":[{"type":"NOT_FOUND","message":"boom"}]}`, expected: "github graphql error: boom"},
		{status: http.StatusBadGateway, body: `oops`, expected: "github returned status 502: oops"},
		{status: http.StatusOK, body: `not json`, expected: "invalid character"},
	} {
		repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(testcase.status)
			_, _ = fmt.Fprint(w, testcase.body)
		})

		_, err := repository.GetOwner("acme")
		if assert.Error(t, err) {
			assert.Contains(t, err.Error(), testcase.expected)
		}
	}
}

func TestRepository_GetOwner_GraphqlRateLimited(t *testing.T) {
	var calls int32
	reset := time.Now().Add(10 * time.Minute).Unix()
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
		_, _ = fmt.Fprint(w, `{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`)
	})

	_, err := repository.GetOwner("acme")
	var rateLimitError *models.RateLimitError
	if assert.True(t, errors.As(err, &rateLimitError)) {
		assert.Equal(t, "graphql", rateLimitError.Resource)
		assert.Equal(t, reset, rateLimitError.Until.Unix())
	}

	// Blocked until the reset: no request is sent
	_, err = repository.GetOwner("acme")
	assert.True(t, errors.As(err, &rateLimitError))
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
}

func TestRepository_SearchIssues(t *testing.T) {
	var pages []string
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/search/issues", r.URL.Path)
		assert.Equal(t, "org:acme is:pr is:open", r.URL.Query().Get("q"))
		assert.Equal(t, "created", r.URL.Query().Get("sort"))
		assert.Equal(t, "asc", r.URL.Query().Get("order"))
		page := r.URL.Query().Get("page")
		pages = append(pages, page)

		// A first full page, then a last one
		count := 100
		if page == "2" {
			count = 1
		}
		items := make([]map[string]interface{}, count)
		for i := range items {
			items[i] = map[string]interface{}{
				"number": i + 1, "title": "t", "repository_url": "https://api.github.com/repos/acme/api",
				"created_at": "2026-11-20T10:00:00Z", "labels": []map[string]string{{"name": "bug"}},
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"total_count": 101, "items": items})
	})

	issues, total, err := repository.SearchIssues("org:acme is:pr is:open", 3)
	if assert.NoError(t, err) {
		assert.Equal(t, []string{"1", "2"}, pages)
		assert.Equal(t, 101, total)
		assert.Len(t, issues, 101)
		assert.Equal(t, models.Issue{
			Number: 1, Title: "t", Repository: "api", Labels: []string{"bug"},
			CreatedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC),
		}, issues[0])
	}

	// maxPages bounds the pages read
	pages = nil
	issues, _, err = repository.SearchIssues("org:acme is:pr is:open", 1)
	if assert.NoError(t, err) {
		assert.Equal(t, []string{"1"}, pages)
		assert.Len(t, issues, 100)
	}
}

func TestRepository_SearchIssues_RateLimited(t *testing.T) {
	var calls int32
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"message":"You have exceeded a secondary rate limit"}`)
	})

	before := time.Now()
	_, _, err := repository.SearchIssues("org:acme is:issue is:open", 3)
	var rateLimitError *models.RateLimitError
	if assert.True(t, errors.As(err, &rateLimitError)) {
		assert.Equal(t, "search", rateLimitError.Resource)
		assert.WithinDuration(t, before.Add(2*time.Minute), rateLimitError.Until, 5*time.Second)
		assert.Contains(t, rateLimitError.Error(), "github search rate limit reached until")
	}

	// The search is blocked, the other REST requests are not
	_, _, err = repository.SearchIssues("org:acme is:issue is:open", 3)
	assert.True(t, errors.As(err, &rateLimitError))
	_, _ = repository.GetWorkflowRuns("acme", "api")
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestRepository_RateLimitHeaders(t *testing.T) {
	for _, testcase := range []struct {
		status  int
		headers map[string]string
		body    string
		limited bool
		pause   time.Duration
	}{
		{status: http.StatusForbidden, headers: map[string]string{"X-RateLimit-Remaining": "0"}, limited: true, pause: time.Minute},
		{status: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "30"}, limited: true, pause: 30 * time.Second},
		{status: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "86400"}, limited: true, pause: time.Hour},
		{status: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "99999999999"}, limited: true, pause: time.Hour},
		{status: http.StatusForbidden, body: `{"message":"You have exceeded a secondary rate limit."}`, limited: true, pause: time.Minute},
		{status: http.StatusForbidden, headers: map[string]string{}, limited: false},
	} {
		repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
			for key, value := range testcase.headers {
				w.Header().Set(key, value)
			}
			w.WriteHeader(testcase.status)
			_, _ = fmt.Fprint(w, testcase.body)
		})

		before := time.Now()
		_, err := repository.GetWorkflowRuns("acme", "api")
		var rateLimitError *models.RateLimitError
		if testcase.limited && assert.True(t, errors.As(err, &rateLimitError)) {
			assert.Equal(t, "core", rateLimitError.Resource)
			assert.WithinDuration(t, before.Add(testcase.pause), rateLimitError.Until, 5*time.Second)
		}
		if !testcase.limited {
			assert.False(t, errors.As(err, &rateLimitError))
			assert.Error(t, err)
		}
	}
}

func TestRepository_GraphqlSecondaryRateLimit(t *testing.T) {
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"message":"You have exceeded a secondary rate limit."}`)
	})

	_, err := repository.GetOwner("acme")
	var rateLimitError *models.RateLimitError
	if assert.True(t, errors.As(err, &rateLimitError)) {
		assert.Equal(t, "graphql", rateLimitError.Resource)
	}
}

func TestRepository_GetWorkflowRuns(t *testing.T) {
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/repos/acme/my%20repo/actions/runs", r.URL.EscapedPath())
		assert.Equal(t, "30", r.URL.Query().Get("per_page"))
		_, _ = fmt.Fprint(w, `{"workflow_runs":[
			{"id":2,"workflow_id":7,"name":"CI","display_title":"fix: login","head_branch":"main","head_sha":"abc","status":"in_progress",
			 "conclusion":null,"created_at":"2026-11-20T10:00:00Z","run_started_at":"2026-11-20T10:01:00Z","updated_at":"2026-11-20T10:02:00Z"},
			{"id":1,"workflow_id":7,"name":"CI","display_title":"docs","head_branch":"main","head_sha":"def","status":"completed",
			 "conclusion":"success","created_at":"2026-11-19T10:00:00Z","run_started_at":null,"updated_at":"2026-11-19T10:05:00Z"}]}`)
	})

	runs, err := repository.GetWorkflowRuns("acme", "my repo")
	if assert.NoError(t, err) {
		assert.Equal(t, []models.WorkflowRun{
			{
				ID: 2, Repository: "my repo", WorkflowID: 7, Workflow: "CI", Title: "fix: login", Branch: "main", HeadSHA: "abc", Status: "in_progress",
				CreatedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC), StartedAt: time.Date(2026, 11, 20, 10, 1, 0, 0, time.UTC),
				UpdatedAt: time.Date(2026, 11, 20, 10, 2, 0, 0, time.UTC),
			},
			{
				ID: 1, Repository: "my repo", WorkflowID: 7, Workflow: "CI", Title: "docs", Branch: "main", HeadSHA: "def", Status: "completed",
				Conclusion: "success", CreatedAt: time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC),
				UpdatedAt: time.Date(2026, 11, 19, 10, 5, 0, 0, time.UTC),
			},
		}, runs)
	}
}

func TestRepository_GetWorkflowRuns_NotFound(t *testing.T) {
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"message":"Not Found"}`)
	})

	_, err := repository.GetWorkflowRuns("acme", "api")
	assert.True(t, models.IsNotFound(err))
	assert.Equal(t, `github returned status 404: {"message":"Not Found"}`, err.Error())
}

func TestRepository_GetOwner_Releases(t *testing.T) {
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"data":{"repositoryOwner":{"__typename":"User","repositories":{"nodes":[
			{"name":"released","releases":{"nodes":[
				{"tagName":"v3","publishedAt":null,"isPrerelease":false,"isDraft":true},
				{"tagName":"v2-rc","publishedAt":"2026-11-19T10:00:00Z","isPrerelease":true,"isDraft":false}]},
			 "tags":{"nodes":[{"name":"v3","target":{"committedDate":"2026-11-20T10:00:00Z"}}]}},
			{"name":"tagged","releases":{"nodes":[]},
			 "tags":{"nodes":[{"name":"v1","target":{"committedDate":"2026-11-18T10:00:00Z"}}]}},
			{"name":"annotated","releases":{"nodes":[]},
			 "tags":{"nodes":[{"name":"v0","target":{"tagger":{"date":"2026-11-17T10:00:00Z"}}}]}},
			{"name":"none","releases":{"nodes":[]},"tags":{"nodes":[]}}
		]}}}}`)
	})

	owner, err := repository.GetOwner("acme")
	if assert.NoError(t, err) {
		day := func(d int) time.Time { return time.Date(2026, 11, d, 10, 0, 0, 0, time.UTC) }
		// A draft is skipped; without release, the latest tag is used
		assert.Equal(t, &models.Release{Tag: "v2-rc", Date: day(19), Prerelease: true}, owner.Repositories[0].LatestRelease)
		assert.Equal(t, &models.Release{Tag: "v1", Date: day(18)}, owner.Repositories[1].LatestRelease)
		assert.Equal(t, &models.Release{Tag: "v0", Date: day(17)}, owner.Repositories[2].LatestRelease)
		assert.Nil(t, owner.Repositories[3].LatestRelease)
	}
}

func TestRepository_GetCommitActivity(t *testing.T) {
	status := http.StatusAccepted
	repository := initGraphqlRepository(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/repos/acme/my%20repo/stats/commit_activity", r.URL.EscapedPath())
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = fmt.Fprint(w, `[{"total":3,"week":1763856000,"days":[0,1,2,0,0,0,0]}]`)
		}
	})

	// GitHub is computing the statistics
	_, err := repository.GetCommitActivity("acme", "my repo")
	assert.Equal(t, errStatsNotReady, err)

	status = http.StatusOK
	weeks, err := repository.GetCommitActivity("acme", "my repo")
	if assert.NoError(t, err) {
		assert.Equal(t, []models.CommitWeek{
			{Start: time.Date(2025, 11, 23, 0, 0, 0, 0, time.UTC), Days: [7]int{0, 1, 2}},
		}, weeks)
	}

	// Empty repository
	status = http.StatusNoContent
	weeks, err = repository.GetCommitActivity("acme", "my repo")
	assert.NoError(t, err)
	assert.Empty(t, weeks)
}

func TestLastSegment(t *testing.T) {
	assert.Equal(t, "api", lastSegment("https://api.github.com/repos/acme/api"))
	assert.Equal(t, "api", lastSegment("api"))
}
