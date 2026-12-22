package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

const siteSummary = "vee creates and runs virtual machines from the command line, " +
	"with QEMU on Linux, macOS and Windows hosts and Apple's Virtualization.framework for macOS guests."

type page struct {
	id      string
	section bool
	title   string
	weight  int
	body    string
}

func (p *page) file() string {
	if p.id == "" {
		return "index.md"
	}
	return p.id + ".md"
}

func (p *page) dir() string {
	if p.section {
		return p.id
	}
	return parent(p.id)
}

func parent(id string) string {
	if d := path.Dir(id); d != "." {
		return d
	}
	return ""
}

type site struct {
	base  string
	pages map[string]*page
}

func loadSite(content, base string) (*site, error) {
	s := &site{base: strings.TrimRight(base, "/"), pages: map[string]*page{}}
	err := filepath.WalkDir(content, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(name) != ".md" {
			return nil
		}
		rel, err := filepath.Rel(content, name)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(name) //nolint:gosec // G304: reads the content directory given on the command line.
		if err != nil {
			return err
		}
		p, err := parsePage(filepath.ToSlash(rel), data)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if p != nil {
			s.pages[p.id] = p
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.pages[""] == nil {
		return nil, fmt.Errorf("%s has no _index.md", content)
	}
	return s, nil
}

func parsePage(rel string, data []byte) (*page, error) {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	rest, ok := bytes.CutPrefix(data, []byte("---\n"))
	if !ok {
		return nil, errors.New("no front matter")
	}
	front, body, ok := bytes.Cut(rest, []byte("\n---\n"))
	if !ok {
		return nil, errors.New("front matter does not end")
	}
	var meta struct {
		Title  string `yaml:"title"`
		Weight int    `yaml:"weight"`
		Draft  bool   `yaml:"draft"`
	}
	if err := yaml.Unmarshal(front, &meta); err != nil {
		return nil, fmt.Errorf("front matter: %w", err)
	}
	if meta.Draft {
		return nil, nil
	}
	if meta.Title == "" {
		return nil, errors.New("no title")
	}
	p := &page{title: meta.Title, weight: meta.Weight, body: strings.TrimSpace(string(body))}
	p.id = strings.TrimSuffix(rel, ".md")
	if path.Base(p.id) == "_index" {
		p.section = true
		p.id = parent(p.id)
	}
	return p, nil
}

func (s *site) url(p *page) string {
	return s.base + "/" + p.file()
}

func (s *site) render() (map[string]string, error) {
	files := map[string]string{}
	bodies := map[string]string{}
	for id, p := range s.pages {
		body, err := s.markdown(p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.file(), err)
		}
		bodies[id] = body
		files[p.file()] = "# " + p.title + "\n\n" + body + "\n"
	}
	files["llms.txt"] = s.index(bodies)
	return files, nil
}

func (s *site) children(id string) []*page {
	var out []*page
	for _, p := range s.pages {
		if p.id != "" && parent(p.id) == id {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.weight != b.weight {
			if a.weight == 0 || b.weight == 0 {
				return b.weight == 0
			}
			return a.weight < b.weight
		}
		return a.title < b.title
	})
	return out
}

func (s *site) index(bodies map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n> %s\n\n", s.pages[""].title, siteSummary)
	b.WriteString("This file lists every page of the site as plain Markdown. ")
	b.WriteString("A page's Markdown address is its normal address with `.md` in place of the trailing slash.\n")

	entry := func(p *page) {
		fmt.Fprintf(&b, "- [%s](%s)", p.title, s.url(p))
		if d := describe(bodies[p.id]); d != "" {
			b.WriteString(": " + d)
		}
		b.WriteString("\n")
	}
	var walk func(id string)
	walk = func(id string) {
		for _, p := range s.children(id) {
			entry(p)
			walk(p.id)
		}
	}

	var loose []*page
	for _, p := range s.children("") {
		if !p.section {
			loose = append(loose, p)
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n", p.title)
		entry(p)
		walk(p.id)
	}
	b.WriteString("\n## Other\n\n")
	entry(s.pages[""])
	for _, p := range loose {
		entry(p)
	}
	return b.String()
}

var (
	relrefRE    = regexp.MustCompile(`\{\{<\s*relref\s+"([^"]*)"\s*>\}\}`)
	buttonRE    = regexp.MustCompile(`\{\{<\s*button\s+relref="([^"]*)"\s*>\}\}(.*?)\{\{<\s*/button\s*>\}\}`)
	hintOpenRE  = regexp.MustCompile(`^\{\{<\s*hint(?:\s+(?:type=)?"?(\w+)"?)?\s*>\}\}$`)
	hintCloseRE = regexp.MustCompile(`^\{\{<\s*/hint\s*>\}\}$`)
	columnRE    = regexp.MustCompile(`^(?:\{\{<\s*/?columns\s*>\}\}|<--->)$`)
	relLinkRE   = regexp.MustCompile(`\]\((\.{1,2}/[^)\s]*|/[^)\s]*)\)`)
	linkRE      = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	blankRE     = regexp.MustCompile(`\n{3,}`)
)

func (s *site) markdown(p *page) (string, error) {
	var errs []error
	lookup := func(ref string) string {
		u, err := s.ref(p, ref)
		if err != nil {
			errs = append(errs, err)
		}
		return u
	}

	body := buttonRE.ReplaceAllStringFunc(p.body, func(m string) string {
		g := buttonRE.FindStringSubmatch(m)
		return "[" + g[2] + "](" + lookup(g[1]) + ")"
	})
	body = relrefRE.ReplaceAllStringFunc(body, func(m string) string {
		return lookup(relrefRE.FindStringSubmatch(m)[1])
	})

	var out []string
	hint := false
	fence := ""
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence == "" {
			if m := hintOpenRE.FindStringSubmatch(trimmed); m != nil {
				kind := m[1]
				if kind == "" {
					kind = "note"
				}
				hint = true
				out = append(out, "> **"+strings.ToUpper(kind[:1])+kind[1:]+":**")
				continue
			}
			if hintCloseRE.MatchString(trimmed) {
				hint = false
				continue
			}
			if columnRE.MatchString(trimmed) {
				continue
			}
		}
		switch {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			mark := trimmed[:1]
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, mark))]
		default:
			line = relLinkRE.ReplaceAllStringFunc(line, func(m string) string {
				u, err := s.relative(p, relLinkRE.FindStringSubmatch(m)[1])
				if err != nil {
					errs = append(errs, err)
				}
				return "](" + u + ")"
			})
		}
		if hint {
			line = strings.TrimRight("> "+line, " ")
		}
		out = append(out, line)
	}
	text := strings.Join(out, "\n")
	if hint || fence != "" {
		errs = append(errs, errors.New("a hint or code block does not end"))
	}
	if i := strings.Index(text, "{{<"); i >= 0 {
		errs = append(errs, fmt.Errorf("unsupported shortcode: %.60q", text[i:]))
	}
	if i := strings.Index(text, "{{%"); i >= 0 {
		errs = append(errs, fmt.Errorf("unsupported shortcode: %.60q", text[i:]))
	}
	return strings.TrimSpace(blankRE.ReplaceAllString(text, "\n\n")), errors.Join(errs...)
}

func (s *site) ref(from *page, ref string) (string, error) {
	target, fragment := splitFragment(ref)
	if target == "" {
		return fragment, nil
	}
	id := strings.Trim(target, "/")
	if strings.HasPrefix(target, "/") {
		if p := s.pages[id]; p != nil {
			return s.url(p) + fragment, nil
		}
		return "", fmt.Errorf("relref %q names no page", ref)
	}
	if p := s.pages[path.Join(from.dir(), id)]; p != nil {
		return s.url(p) + fragment, nil
	}
	var found []*page
	for _, p := range s.pages {
		if p.id == id || strings.HasSuffix(p.id, "/"+id) {
			found = append(found, p)
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("relref %q matches %d pages", ref, len(found))
	}
	return s.url(found[0]) + fragment, nil
}

func (s *site) relative(from *page, link string) (string, error) {
	target, fragment := splitFragment(link)
	id := strings.Trim(path.Join("/", from.id, target), "/")
	if strings.HasPrefix(target, "/") {
		id = strings.Trim(path.Clean(target), "/")
	}
	if p := s.pages[id]; p != nil {
		return s.url(p) + fragment, nil
	}
	return "", fmt.Errorf("link %q leads to no page", link)
}

func splitFragment(ref string) (target, fragment string) {
	if i := strings.Index(ref, "#"); i >= 0 {
		return ref[:i], ref[i:]
	}
	return ref, ""
}

func describe(body string) string {
	first, _, _ := strings.Cut(body, "\n\n")
	if first == "" || strings.ContainsAny(first[:1], "#`|>-{<~") {
		return ""
	}
	text := linkRE.ReplaceAllString(strings.Join(strings.Fields(first), " "), "$1")
	if i := strings.Index(text, ". "); i >= 0 {
		text = text[:i+1]
	}
	return strings.TrimSuffix(text, ":")
}
