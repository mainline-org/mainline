package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/mainline-org/mainline/internal/domain"
)

// The caller opts in. Resolve only public GitHub host syntax and never
// forward a remote URL, credentials, local commits, branch names or notes.
var githubOrigin = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+)/?$`)
var prIntent = regexp.MustCompile(`(?m)^\*\*Intent:\*\* \x60(int_[0-9a-f]{8,64})\x60\s*$`)

type githubPull struct {
	Number        int
	Draft, Merged bool
	State, Body   string
	Merge         string `json:"merge_commit_sha"`
	Head, Base    struct {
		SHA  string
		Repo struct {
			FullName string `json:"full_name"`
		}
	}
}

type githubComment struct {
	ID   int64
	Body string
	User struct{ Login, Type string }
}

type githubReader func(context.Context, string, any) error

func readGitHub(ctx context.Context, endpoint string, out any) error {
	body, err := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "--method", "GET", endpoint).Output()
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func checkGitHub(review *domain.RecordReview, view *domain.MainlineView, remote string, get githubReader) {
	src := &domain.ReviewSource{Status: "unavailable", CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	review.GitHub = src
	m := githubOrigin.FindStringSubmatch(remote)
	if m == nil {
		return
	}
	repo := strings.TrimSuffix(m[1], ".git")
	_, name, _ := strings.Cut(repo, "/")
	if name == "" || name == "." || name == ".." {
		return
	}
	src.Repository, src.Status = repo, "checked"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	root := "repos/" + repo
	url := func(pr int) string { return fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr) }
	if len(review.Proposals) > 0 {
		var pulls []githubPull
		// Match against open PRs in memory, including drafts. No match
		// remains unknown even if the first page is complete.
		if err := get(ctx, root+"/pulls?state=open&per_page=100", &pulls); err != nil {
			src.Status = "partial"
		} else {
			if len(pulls) >= 100 {
				src.Status = "partial"
			}
			for i, p := range review.Proposals {
				if p.CodeCommit == "" {
					continue
				}
				var match *githubPull
				for j := range pulls {
					pr := &pulls[j]
					if pr.Number <= 0 || pr.State != "open" || !strings.EqualFold(pr.Base.Repo.FullName, repo) || pr.Head.SHA != p.CodeCommit {
						continue
					}
					if match != nil {
						match = nil
						break
					}
					match = pr
				}
				if match != nil {
					p.PR, p.PRURL, p.State = match.Number, url(match.Number), "open"
					if match.Draft {
						p.State = "draft"
					}
					review.Proposals[i] = p
				}
			}
		}
	}
	for i := range review.Groups {
		g := &review.Groups[i]
		if g.PR == 0 {
			continue
		}
		var pr githubPull
		if err := get(ctx, fmt.Sprintf("%s/pulls/%d", root, g.PR), &pr); err != nil || pr.Number != g.PR || !pr.Merged || pr.Merge != g.Merge || pr.Head.SHA != g.Head || !strings.EqualFold(pr.Base.Repo.FullName, repo) {
			src.Status = "partial"
			continue
		}
		g.PRURL = url(g.PR)
		if g.Kind != "missing_record" || pr.Head.Repo.FullName == "" || strings.EqualFold(pr.Head.Repo.FullName, repo) {
			continue
		}
		mentions := prIntent.FindAllStringSubmatch(pr.Body, 2)
		if len(mentions) != 1 {
			continue
		}
		g.Mentioned = mentions[0][1]
		found := false
		for _, iv := range view.Intents {
			if iv.IntentID == g.Mentioned {
				found = true
				break
			}
		}
		if found {
			continue
		}
		var comments []githubComment
		if err := get(ctx, fmt.Sprintf("%s/issues/%d/comments?per_page=100", root, g.PR), &comments); err != nil || len(comments) >= 100 {
			src.Status = "partial"
			continue
		}
		for j := len(comments) - 1; j >= 0; j-- {
			c := comments[j]
			if c.ID <= 0 || c.User.Type != "Bot" || c.User.Login != "github-actions[bot]" || !strings.HasPrefix(c.Body, "<!-- mainline:fork-pr-import:v1 -->\n") {
				continue
			}
			if strings.HasPrefix(c.Body, "<!-- mainline:fork-pr-import:v1 -->\n### Mainline fork PR import\n\nStatus: **Mainline fork PR import failed**") {
				g.Kind = "import_failed"
				g.CommentURL = fmt.Sprintf("%s#issuecomment-%d", g.PRURL, c.ID)
			}
			break
		}
	}
}
