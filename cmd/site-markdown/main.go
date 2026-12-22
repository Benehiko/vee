package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	content := flag.String("content", "site/content", "directory with the site's Markdown pages")
	out := flag.String("out", "site/public", "directory to write llms.txt and the .md pages to")
	base := flag.String("base-url", "https://vee.benehiko.com", "address the site is served from")
	flag.Parse()

	if err := run(*content, *out, *base); err != nil {
		fmt.Fprintln(os.Stderr, "site-markdown:", err)
		os.Exit(1)
	}
}

func run(content, out, base string) error {
	s, err := loadSite(content, base)
	if err != nil {
		return err
	}
	files, err := s.render()
	if err != nil {
		return err
	}
	for name, text := range files {
		dest := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(dest, []byte(text), 0o600); err != nil {
			return err
		}
	}
	fmt.Printf("wrote llms.txt and %d Markdown pages to %s\n", len(s.pages), out)
	return nil
}
