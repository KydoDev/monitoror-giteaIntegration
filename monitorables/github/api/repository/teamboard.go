package repository

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/monitoror/monitoror/monitorables/github/api/models"
)

const (
	maxRESTBodySize        = 8 << 20 // 8 MiB: a search page holds 100 issues with their bodies
	maxSnapshotBodySize    = 4 << 20 // 4 MiB
	searchPageSize         = 100
	workflowRunsPageSize   = 30
	defaultRateLimitPause  = time.Minute
	maxRateLimitPause      = time.Hour
	graphqlRateLimitedType = "RATE_LIMITED"
)

// ownerQuery reads the snapshot of an owner (user or organization) used by the team board tiles
const ownerQuery = `query($login: String!) {
  repositoryOwner(login: $login) {
    __typename
    repositories(first: 100, ownerAffiliations: OWNER, orderBy: {field: PUSHED_AT, direction: DESC}) {
      nodes {
        name
        isArchived
        isEmpty
        pushedAt
        pullRequests(states: OPEN) { totalCount }
        issues(states: OPEN) { totalCount }
        milestones(states: OPEN, first: 10) {
          nodes {
            number
            title
            dueOn
            open: issues(states: OPEN) { totalCount }
            closed: issues(states: CLOSED) { totalCount }
          }
        }
        releases(first: 3, orderBy: {field: CREATED_AT, direction: DESC}) {
          nodes { tagName publishedAt isPrerelease isDraft }
        }
        tags: refs(refPrefix: "refs/tags/", first: 1, orderBy: {field: TAG_COMMIT_DATE, direction: DESC}) {
          nodes {
            name
            target {
              ... on Commit { committedDate }
              ... on Tag { tagger { date } }
            }
          }
        }
        defaultBranchRef {
          name
          target {
            ... on Commit {
              statusCheckRollup { state }
              history(first: 5) {
                nodes { messageHeadline committedDate author { name user { login } } }
              }
            }
          }
        }
      }
    }
  }
}`

var errStatsNotReady = errors.New("github is computing the statistics of this repository")

type (
	// rateLimits remembers until when each GitHub rate limit (core, search, graphql) is reached
	rateLimits struct {
		mutex sync.Mutex
		until map[string]time.Time
	}

	graphqlError struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}

	ownerResponse struct {
		Data struct {
			RepositoryOwner *struct {
				Typename     string `json:"__typename"`
				Repositories struct {
					Nodes []struct {
						Name         string    `json:"name"`
						IsArchived   bool      `json:"isArchived"`
						IsEmpty      bool      `json:"isEmpty"`
						PushedAt     time.Time `json:"pushedAt"`
						PullRequests struct {
							TotalCount int `json:"totalCount"`
						} `json:"pullRequests"`
						Issues struct {
							TotalCount int `json:"totalCount"`
						} `json:"issues"`
						Milestones struct {
							Nodes []struct {
								Number int        `json:"number"`
								Title  string     `json:"title"`
								DueOn  *time.Time `json:"dueOn"`
								Open   struct {
									TotalCount int `json:"totalCount"`
								} `json:"open"`
								Closed struct {
									TotalCount int `json:"totalCount"`
								} `json:"closed"`
							} `json:"nodes"`
						} `json:"milestones"`
						Releases struct {
							Nodes []struct {
								TagName      string     `json:"tagName"`
								PublishedAt  *time.Time `json:"publishedAt"`
								IsPrerelease bool       `json:"isPrerelease"`
								IsDraft      bool       `json:"isDraft"`
							} `json:"nodes"`
						} `json:"releases"`
						Tags struct {
							Nodes []struct {
								Name   string `json:"name"`
								Target struct {
									CommittedDate *time.Time `json:"committedDate"`
									Tagger        *struct {
										Date *time.Time `json:"date"`
									} `json:"tagger"`
								} `json:"target"`
							} `json:"nodes"`
						} `json:"tags"`
						DefaultBranchRef *struct {
							Name   string `json:"name"`
							Target struct {
								StatusCheckRollup *struct {
									State string `json:"state"`
								} `json:"statusCheckRollup"`
								History struct {
									Nodes []struct {
										MessageHeadline string    `json:"messageHeadline"`
										CommittedDate   time.Time `json:"committedDate"`
										Author          struct {
											Name string `json:"name"`
											User *struct {
												Login string `json:"login"`
											} `json:"user"`
										} `json:"author"`
									} `json:"nodes"`
								} `json:"history"`
							} `json:"target"`
						} `json:"defaultBranchRef"`
					} `json:"nodes"`
				} `json:"repositories"`
			} `json:"repositoryOwner"`
		} `json:"data"`
		Errors []graphqlError `json:"errors"`
	}

	searchResponse struct {
		TotalCount int `json:"total_count"`
		Items      []struct {
			Number        int       `json:"number"`
			Title         string    `json:"title"`
			RepositoryURL string    `json:"repository_url"`
			CreatedAt     time.Time `json:"created_at"`
			Labels        []struct {
				Name string `json:"name"`
			} `json:"labels"`
		} `json:"items"`
	}

	workflowRunsResponse struct {
		WorkflowRuns []struct {
			ID           int64      `json:"id"`
			WorkflowID   int64      `json:"workflow_id"`
			Name         string     `json:"name"`
			DisplayTitle string     `json:"display_title"`
			HeadBranch   string     `json:"head_branch"`
			HeadSHA      string     `json:"head_sha"`
			Status       string     `json:"status"`
			Conclusion   *string    `json:"conclusion"`
			CreatedAt    time.Time  `json:"created_at"`
			RunStartedAt *time.Time `json:"run_started_at"`
			UpdatedAt    time.Time  `json:"updated_at"`
		} `json:"workflow_runs"`
	}

	commitActivityResponse []struct {
		Week int64 `json:"week"`
		Days []int `json:"days"`
	}
)

// GetOwner reads the snapshot of a user or an organization in one GraphQL query:
// its 100 most recently pushed repositories, with open counts, milestones and latest commits.
func (gr *githubRepository) GetOwner(owner string) (*models.Owner, error) {
	result := &ownerResponse{}
	if err := gr.graphQL(ownerQuery, map[string]interface{}{"login": owner}, maxSnapshotBodySize, result, &result.Errors); err != nil {
		return nil, err
	}

	data := result.Data.RepositoryOwner
	if data == nil {
		return nil, fmt.Errorf("github owner %q not found", owner)
	}

	snapshot := &models.Owner{Organization: data.Typename == "Organization"}
	for _, node := range data.Repositories.Nodes {
		repository := models.OwnerRepository{
			Name:             node.Name,
			Archived:         node.IsArchived,
			Empty:            node.IsEmpty,
			PushedAt:         node.PushedAt,
			OpenPullRequests: node.PullRequests.TotalCount,
			OpenIssues:       node.Issues.TotalCount,
		}
		for _, milestone := range node.Milestones.Nodes {
			repository.Milestones = append(repository.Milestones, models.Milestone{
				Number:       milestone.Number,
				Title:        milestone.Title,
				DueOn:        milestone.DueOn,
				OpenIssues:   milestone.Open.TotalCount,
				ClosedIssues: milestone.Closed.TotalCount,
			})
		}
		for _, release := range node.Releases.Nodes {
			if !release.IsDraft && release.PublishedAt != nil {
				repository.LatestRelease = &models.Release{Tag: release.TagName, Date: *release.PublishedAt, Prerelease: release.IsPrerelease}
				break
			}
		}
		if repository.LatestRelease == nil && len(node.Tags.Nodes) > 0 {
			tag := node.Tags.Nodes[0]
			release := &models.Release{Tag: tag.Name}
			if tag.Target.CommittedDate != nil {
				release.Date = *tag.Target.CommittedDate
			} else if tag.Target.Tagger != nil && tag.Target.Tagger.Date != nil {
				release.Date = *tag.Target.Tagger.Date
			}
			repository.LatestRelease = release
		}
		if branch := node.DefaultBranchRef; branch != nil {
			repository.DefaultBranch = branch.Name
			if branch.Target.StatusCheckRollup != nil {
				repository.ChecksState = branch.Target.StatusCheckRollup.State
			}
			for _, commit := range branch.Target.History.Nodes {
				author := commit.Author.Name
				if commit.Author.User != nil && commit.Author.User.Login != "" {
					author = commit.Author.User.Login
				}
				repository.Commits = append(repository.Commits, models.BranchCommit{
					Message: commit.MessageHeadline,
					Author:  author,
					Date:    commit.CommittedDate,
				})
			}
		}
		snapshot.Repositories = append(snapshot.Repositories, repository)
	}

	return snapshot, nil
}

// SearchIssues returns the issues or pull requests matching query, oldest first, read on maxPages pages
// of 100 at most, with the total count of the search.
func (gr *githubRepository) SearchIssues(query string, maxPages int) ([]models.Issue, int, error) {
	var issues []models.Issue
	total := 0
	for page := 1; page <= maxPages; page++ {
		result := &searchResponse{}
		values := url.Values{
			"q":        {query},
			"sort":     {"created"},
			"order":    {"asc"},
			"per_page": {strconv.Itoa(searchPageSize)},
			"page":     {strconv.Itoa(page)},
		}
		if err := gr.getJSON("search/issues", values, result); err != nil {
			return nil, 0, err
		}

		total = result.TotalCount
		for _, item := range result.Items {
			issue := models.Issue{
				Number:     item.Number,
				Title:      item.Title,
				Repository: lastSegment(item.RepositoryURL),
				CreatedAt:  item.CreatedAt,
			}
			for _, label := range item.Labels {
				issue.Labels = append(issue.Labels, label.Name)
			}
			issues = append(issues, issue)
		}

		if len(result.Items) < searchPageSize {
			break
		}
	}

	return issues, total, nil
}

// GetWorkflowRuns returns the latest workflow runs of a repository, newest first
func (gr *githubRepository) GetWorkflowRuns(owner, repository string) ([]models.WorkflowRun, error) {
	result := &workflowRunsResponse{}
	path := fmt.Sprintf("repos/%s/%s/actions/runs", url.PathEscape(owner), url.PathEscape(repository))
	if err := gr.getJSON(path, url.Values{"per_page": {strconv.Itoa(workflowRunsPageSize)}}, result); err != nil {
		return nil, err
	}

	runs := make([]models.WorkflowRun, 0, len(result.WorkflowRuns))
	for _, run := range result.WorkflowRuns {
		workflowRun := models.WorkflowRun{
			ID:         run.ID,
			Repository: repository,
			WorkflowID: run.WorkflowID,
			Workflow:   run.Name,
			Title:      run.DisplayTitle,
			Branch:     run.HeadBranch,
			HeadSHA:    run.HeadSHA,
			Status:     run.Status,
			CreatedAt:  run.CreatedAt,
			UpdatedAt:  run.UpdatedAt,
		}
		if run.Conclusion != nil {
			workflowRun.Conclusion = *run.Conclusion
		}
		if run.RunStartedAt != nil {
			workflowRun.StartedAt = *run.RunStartedAt
		}
		runs = append(runs, workflowRun)
	}

	return runs, nil
}

// GetCommitActivity returns the commits of each day of the last 52 weeks of a repository (default branch,
// every author), oldest week first.
// GitHub computes these statistics in the background: the first request may fail with errStatsNotReady.
func (gr *githubRepository) GetCommitActivity(owner, repository string) ([]models.CommitWeek, error) {
	var result commitActivityResponse
	path := fmt.Sprintf("repos/%s/%s/stats/commit_activity", url.PathEscape(owner), url.PathEscape(repository))
	if err := gr.getJSON(path, nil, &result); err != nil {
		return nil, err
	}

	weeks := make([]models.CommitWeek, 0, len(result))
	for _, week := range result {
		commitWeek := models.CommitWeek{Start: time.Unix(week.Week, 0).UTC()}
		copy(commitWeek.Days[:], week.Days)
		weeks = append(weeks, commitWeek)
	}

	return weeks, nil
}

// getJSON sends a GET request to the REST API and decodes the JSON response into target
func (gr *githubRepository) getJSON(path string, query url.Values, target interface{}) error {
	resource := "core"
	if strings.HasPrefix(path, "search/") {
		resource = "search"
	}
	if err := gr.limits.check(resource); err != nil {
		return err
	}

	requestURL := gr.restURL + path
	if len(query) > 0 {
		requestURL += "?" + query.Encode()
	}
	request, err := http.NewRequest(http.MethodGet, requestURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/vnd.github+json")

	response, err := gr.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if err := gr.limits.update(resource, response); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxRESTBodySize))
	if err != nil {
		return err
	}
	switch {
	case response.StatusCode == http.StatusAccepted:
		return errStatsNotReady
	case response.StatusCode == http.StatusNoContent:
		return nil
	case isSecondaryRateLimit(response.StatusCode, data):
		return gr.limits.block(resource, response.Header)
	case response.StatusCode != http.StatusOK:
		return &models.StatusError{StatusCode: response.StatusCode, Body: truncate(strings.TrimSpace(string(data)))}
	}

	return json.Unmarshal(data, target)
}

// graphQL sends a GraphQL query and decodes the JSON response into target; errors points to the errors of target
func (gr *githubRepository) graphQL(query string, variables map[string]interface{}, maxBodySize int64, target interface{}, errs *[]graphqlError) error {
	if err := gr.limits.check("graphql"); err != nil {
		return err
	}

	body, err := json.Marshal(map[string]interface{}{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodPost, gr.graphqlURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := gr.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if err := gr.limits.update("graphql", response); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBodySize))
	if err != nil {
		return err
	}
	if isSecondaryRateLimit(response.StatusCode, data) {
		return gr.limits.block("graphql", response.Header)
	}
	if response.StatusCode != http.StatusOK {
		return &models.StatusError{StatusCode: response.StatusCode, Body: truncate(strings.TrimSpace(string(data)))}
	}
	if err := json.Unmarshal(data, target); err != nil {
		return err
	}

	// GraphQL reports most errors with a 200 status
	if len(*errs) > 0 {
		for _, graphqlErr := range *errs {
			if graphqlErr.Type == graphqlRateLimitedType {
				return gr.limits.block("graphql", response.Header)
			}
		}
		return fmt.Errorf("github graphql error: %s", truncate((*errs)[0].Message))
	}

	return nil
}

// isSecondaryRateLimit tells a secondary rate limit that GitHub reports only in the body of a 403
// (without Retry-After nor a zero X-RateLimit-Remaining)
func isSecondaryRateLimit(statusCode int, body []byte) bool {
	return statusCode == http.StatusForbidden && strings.Contains(strings.ToLower(string(body)), "secondary rate limit")
}

func newRateLimits() *rateLimits {
	return &rateLimits{until: make(map[string]time.Time)}
}

// check returns a RateLimitError while the rate limit of resource is reached
func (l *rateLimits) check(resource string) error {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if until, ok := l.until[resource]; ok && time.Now().Before(until) {
		return &models.RateLimitError{Resource: resource, Until: until}
	}
	return nil
}

// update blocks resource and returns a RateLimitError when the response reports a reached rate limit:
// 429, or 403 with no remaining request or a Retry-After header (secondary rate limit)
func (l *rateLimits) update(resource string, response *http.Response) error {
	limited := response.StatusCode == http.StatusTooManyRequests ||
		(response.StatusCode == http.StatusForbidden &&
			(response.Header.Get("X-RateLimit-Remaining") == "0" || response.Header.Get("Retry-After") != ""))
	if !limited {
		return nil
	}
	return l.block(resource, response.Header)
}

// block blocks resource until the time given by the headers (Retry-After, then X-RateLimit-Reset),
// a minute without them, an hour at most
func (l *rateLimits) block(resource string, header http.Header) error {
	now := time.Now()
	until := now.Add(defaultRateLimitPause)
	if seconds, err := strconv.Atoi(header.Get("Retry-After")); err == nil && seconds > 0 {
		if seconds > int(maxRateLimitPause.Seconds()) {
			seconds = int(maxRateLimitPause.Seconds())
		}
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if reset, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > now.Unix() {
		until = time.Unix(reset, 0)
	}
	if until.After(now.Add(maxRateLimitPause)) {
		until = now.Add(maxRateLimitPause)
	}

	l.mutex.Lock()
	l.until[resource] = until
	l.mutex.Unlock()

	return &models.RateLimitError{Resource: resource, Until: until}
}

// lastSegment returns the last segment of a URL path ("https://api.github.com/repos/org/api" -> "api")
func lastSegment(value string) string {
	return value[strings.LastIndex(value, "/")+1:]
}
