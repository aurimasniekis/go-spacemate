package chat

import (
	"context"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/spaces"
)

const (
	knowledgeAge  = 5 * time.Minute
	maxDocument   = 60_000
	maxExcerpt    = 700
	maxCached     = 500
	maxCandidates = 60
)

// Document is a file of the space's knowledge.
type Document struct {
	Role string `json:"role"`
	Path string `json:"path"`
	Text string `json:"-"`
}

func (d Document) name() string { return d.Role + "/" + d.Path }

// knowledge remembers what SpaceMan was asked for a few minutes, so that one
// answer does not fetch the same files over and over.
type knowledge struct {
	mu    sync.Mutex
	files map[string]cached
	fetch func(ctx context.Context, upstream, role, path string) (string, error)
}

type cached struct {
	at   time.Time
	text string
	list []string
}

func (k *knowledge) get(key string, load func() (cached, error)) (cached, error) {
	k.mu.Lock()
	c, ok := k.files[key]
	k.mu.Unlock()
	if ok && time.Since(c.at) < knowledgeAge {
		return c, nil
	}
	c, err := load()
	if err != nil {
		return c, err
	}
	c.at = time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.files == nil || len(k.files) >= maxCached {
		k.files = map[string]cached{}
	}
	k.files[key] = c
	return c, nil
}

func (s *Service) fetchFile(ctx context.Context, upstream, role, file string) (string, error) {
	c, err := s.spaces.SpaceMan(ctx, spaces.ForReading)
	if err != nil {
		return "", err
	}
	return c.MemoryFile(ctx, upstream, role, file)
}

// documents lists what an audience may read: files a source names, and no
// others. A pattern matches within one directory, as path.Match does.
func (s *Service) documents(ctx context.Context, sp spaces.Space, l spaces.Level) ([]Document, error) {
	out := []Document{}
	for _, src := range spaces.SourcesFor(sp, l) {
		c, err := s.knowledge.get(sp.UpstreamID+"\n"+src.Role, func() (cached, error) {
			c, err := s.spaces.SpaceMan(ctx, spaces.ForReading)
			if err != nil {
				return cached{}, err
			}
			list, err := c.MemoryFiles(ctx, sp.UpstreamID, src.Role)
			return cached{list: list}, spaces.Upstream(err)
		})
		if err != nil {
			return nil, err
		}
		for _, f := range c.list {
			d := Document{Role: src.Role, Path: f}
			if ok, _ := path.Match(src.Pattern, f); ok && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	return out[:min(len(out), maxCandidates)], nil
}

func (s *Service) read(ctx context.Context, sp spaces.Space, d Document) (Document, error) {
	c, err := s.knowledge.get(sp.UpstreamID+"\n"+d.Role+"\n"+d.Path, func() (cached, error) {
		text, err := s.knowledge.fetch(ctx, sp.UpstreamID, d.Role, d.Path)
		return cached{text: clean(text, maxDocument)}, spaces.Upstream(err)
	})
	d.Text = c.text
	return d, err
}

// Excerpt is a paragraph that contains words somebody looked for.
type Excerpt struct {
	Document string `json:"document"`
	Text     string `json:"text"`
	score    int
}

// excerpts finds the paragraphs that contain most of the words.
func excerpts(docs []Document, question string) []Excerpt {
	words := []string{}
	for _, w := range strings.FieldsFunc(strings.ToLower(question), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r <= 127
	}) {
		if len(w) > 2 && !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	out := []Excerpt{}
	for _, d := range docs {
		for _, para := range strings.Split(d.Text, "\n\n") {
			low, score := strings.ToLower(para), 0
			for _, w := range words {
				if strings.Contains(low, w) {
					score++
				}
			}
			if score > 0 {
				r := []rune(strings.TrimSpace(para))
				out = append(out, Excerpt{d.name(), string(r[:min(len(r), maxExcerpt)]), score})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Excerpt) int { return b.score - a.score })
	return out[:min(len(out), 10)]
}
