package hub

import (
	"html/template"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/mainline-org/mainline/internal/gitops"
)

type architectureSource struct {
	Anchor, Commit, Reference, URL string
	Lines                          []architectureSourceLine
}

type architectureSourceLine struct {
	Number int
	Text   string
	Target bool
}

func architectureReference(ref string) (string, int) {
	i := strings.LastIndexByte(ref, ':')
	if i > 0 {
		if line, err := strconv.Atoi(ref[i+1:]); err == nil && line > 0 {
			return ref[:i], line
		}
	}
	return ref, 0
}

func architectureRemote(origin string) (*url.URL, string) {
	if strings.HasPrefix(origin, "git@") {
		host, repo, ok := strings.Cut(strings.TrimPrefix(origin, "git@"), ":")
		if ok {
			origin = "https://" + host + "/" + repo
		}
	}
	remote, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || (remote.Scheme != "https" && remote.Scheme != "ssh") ||
		remote.RawQuery != "" || remote.Fragment != "" {
		return nil, ""
	}
	var prefix string
	switch remote.Host {
	case "github.com":
		prefix = "/blob/"
	case "gitlab.com":
		prefix = "/-/blob/"
	default:
		return nil, ""
	}
	remote.Scheme, remote.User = "https", nil
	remote.Path = strings.TrimSuffix(strings.TrimRight(remote.Path, "/"), ".git")
	return remote, prefix
}

func populateArchitectureSources(git *gitops.Git, view *architectureView, snapshots ...architectureSnapshot) {
	origin, _ := git.Run("remote", "get-url", "origin")
	remote, prefix := architectureRemote(origin)
	view.sources = make(map[string]architectureSource)
	batch, _ := git.OpenCatFileBatch()
	if batch != nil {
		defer batch.Close()
	}
	for _, snapshot := range snapshots {
		fileCache := make(map[string][]string)
		onOrigin := false
		if remote != nil {
			refs, _ := git.Run("for-each-ref", "--contains", snapshot.Commit, "--format=%(refname)", "refs/remotes/origin")
			onOrigin = strings.TrimSpace(refs) != ""
		}
		for _, ref := range architectureReferences(snapshot) {
			id := snapshot.Commit + ":" + ref
			file, line := architectureReference(ref)
			if !validDesignPath(file) || snapshot.tracked[file] == "" {
				continue
			}
			source := architectureSource{Commit: snapshot.Commit, Reference: ref}
			if onOrigin {
				link := *remote
				link.Path += prefix + snapshot.Commit + "/" + file
				if line > 0 {
					link.Fragment = "L" + strconv.Itoa(line)
				}
				source.URL = link.String()
			} else if line > 0 {
				lines, cached := fileCache[file]
				if !cached {
					if batch != nil {
						if body, err := batch.Read(snapshot.tracked[file]); err == nil {
							lines = strings.Split(string(body), "\n")
						}
					} else if body, err := git.Run("show", snapshot.Commit+":"+file); err == nil {
						lines = strings.Split(body, "\n")
					}
					fileCache[file] = lines
				}
				if line <= len(lines) {
					source.Anchor = architectureAnchor("source", id)
					for n := max(1, line-2); n <= min(len(lines), line+4); n++ {
						source.Lines = append(source.Lines, architectureSourceLine{n, lines[n-1], n == line})
					}
				}
			}
			if source.Anchor != "" || source.URL != "" {
				view.sources[id] = source
			}
		}
	}
}

func architectureReferences(snapshot architectureSnapshot) []string {
	refs := make(map[string]bool)
	for _, node := range snapshot.System.Nodes {
		for _, ref := range node.Evidence {
			refs[ref] = true
		}
	}
	for _, edge := range snapshot.System.Edges {
		for _, ref := range edge.Evidence {
			refs[ref] = true
		}
	}
	for _, edge := range snapshot.Design.Edges {
		for _, ref := range edge.Evidence {
			refs[ref] = true
		}
	}
	for _, flow := range snapshot.Flows {
		for _, steps := range [][]architectureFlowStep{flow.Steps, flow.Outcomes} {
			for _, step := range steps {
				for _, ref := range step.Evidence {
					refs[ref] = true
				}
			}
		}
		for _, test := range flow.Tests {
			refs[test.Evidence] = true
		}
	}
	for _, r := range snapshot.Rules {
		for _, test := range r.Tests {
			refs[test.Evidence] = true
		}
		for _, ref := range r.Evidence {
			refs[ref] = true
		}
	}
	for _, state := range snapshot.States {
		for _, tr := range state.Transitions {
			for _, ref := range tr.Evidence {
				refs[ref] = true
			}
		}
	}
	out := make([]string, 0, len(refs))
	for ref := range refs {
		out = append(out, ref)
	}
	sort.Strings(out)
	return out
}

func architectureSourceLink(page pageCtx, commit, ref string) string {
	if page.Architecture == nil {
		return ""
	}
	source := page.Architecture.sources[commit+":"+ref]
	if source.URL != "" {
		return source.URL
	}
	if source.Anchor != "" {
		return page.RootPath + "architecture-source.html#" + source.Anchor
	}
	return ""
}

var architectureSourceTemplate = template.Must(template.New("source").Parse(`
<!DOCTYPE html><html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Architecture source evidence</title><link rel="stylesheet" href="assets/style.css">
<main class="content">
<h1>Architecture source evidence</h1><p><a href="architecture.html">Architecture</a></p>
{{range .}}<details open id="{{.Anchor}}">
  <summary><code>{{.Reference}}</code> <code>{{.Commit}}</code></summary>
  <pre>{{range .Lines}}{{if .Target}}<mark>{{end}}{{.Number}}  {{.Text}}{{if .Target}}</mark>{{end}}{{"\n"}}{{end}}</pre>
</details>{{end}}
</main></html>`))

func writeArchitectureSources(dir string, view *architectureView) error {
	if view == nil {
		return nil
	}
	var local []architectureSource
	for _, source := range view.sources {
		if source.Anchor != "" {
			local = append(local, source)
		}
	}
	if len(local) == 0 {
		return nil
	}
	sort.Slice(local, func(i, j int) bool {
		return local[i].Commit+":"+local[i].Reference < local[j].Commit+":"+local[j].Reference
	})
	file, err := os.Create(filepath.Join(dir, "architecture-source.html"))
	if err != nil {
		return err
	}
	defer file.Close()
	return architectureSourceTemplate.Execute(file, local)
}
