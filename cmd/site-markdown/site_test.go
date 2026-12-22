package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testBase = "https://example.test"

func testSite(t *testing.T, files map[string]string) *site {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		dest := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := loadSite(dir, testBase+"/")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRender(t *testing.T) {
	s := testSite(t, map[string]string{
		"_index.md":     "---\ntitle: home\n---\n\nWelcome.\n\n{{< button relref=\"/a/two/\" >}}Go{{< /button >}}\n",
		"a/_index.md":   "---\ntitle: Section A\nweight: 1\n---\n\n[one]({{< relref \"one\" >}})\n",
		"a/one.md":      "---\ntitle: One\nweight: 20\n---\n\nFirst page. More.\n\n{{< hint type=note >}}\nSee [two](../two/#part).\n{{< /hint >}}\n\n```sh\necho '](../nowhere/)'\n```\n",
		"a/two.md":      "---\ntitle: Two\nweight: 10\n---\n\n[three]({{< relref \"three#x\" >}})\n",
		"b/_index.md":   "---\ntitle: Section B\nweight: 2\n---\n",
		"b/three.md":    "---\ntitle: Three\n---\n\ntext\n",
		"b/unlisted.md": "---\ntitle: Draft\ndraft: true\n---\n\ntext\n",
	})
	files, err := s.render()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"index.md":   "# home\n\nWelcome.\n\n[Go](https://example.test/a/two.md)\n",
		"a.md":       "# Section A\n\n[one](https://example.test/a/one.md)\n",
		"a/one.md":   "# One\n\nFirst page. More.\n\n> **Note:**\n> See [two](https://example.test/a/two.md#part).\n\n```sh\necho '](../nowhere/)'\n```\n",
		"a/two.md":   "# Two\n\n[three](https://example.test/b/three.md#x)\n",
		"b/three.md": "# Three\n\ntext\n",
	}
	for name, text := range want {
		if files[name] != text {
			t.Errorf("%s:\n got %q\nwant %q", name, files[name], text)
		}
	}
	if _, ok := files["b/unlisted.md"]; ok {
		t.Error("a draft was published")
	}
	index := files["llms.txt"]
	two := strings.Index(index, "](https://example.test/a/two.md)")
	one := strings.Index(index, "- [One](https://example.test/a/one.md): First page.\n")
	if two < 0 || one < 0 || two > one {
		t.Errorf("llms.txt misses a page or ignores weights:\n%s", index)
	}
}

func TestRenderRefusesBrokenPages(t *testing.T) {
	for name, body := range map[string]string{
		"relref":    `[x]({{< relref "missing" >}})`,
		"link":      "[x](../missing/)",
		"shortcode": "{{< mermaid >}}",
	} {
		t.Run(name, func(t *testing.T) {
			s := testSite(t, map[string]string{"_index.md": "---\ntitle: home\n---\n\n" + body + "\n"})
			if _, err := s.render(); err == nil {
				t.Error("render accepted a broken page")
			}
		})
	}
}

func TestSiteContent(t *testing.T) {
	s, err := loadSite("../../site/content", testBase)
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.render()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range s.pages {
		if n := strings.Count(files["llms.txt"], "]("+s.url(p)+")"); n != 1 {
			t.Errorf("llms.txt lists %s %d times, want once", p.file(), n)
		}
	}
}
