package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"github.com/BurntSushi/toml"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/renderer/html"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type SearchEntry struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Date    string `json:"date"`
	Content string `json:"content"`
}
type Page struct {
	Meta     map[string]any // title, date, tags, draft
	Content  string
	RawBody  string
	URL      string
	FilePath string
}

func (p *Page) parse(filecontent string) error {
	file, err := os.Open(filecontent)
	if err != nil {
		log.Fatalf("failed to open file: %v", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)

	if !scanner.Scan() {
		fmt.Println("file is empty or gone?")
		return nil
	}

	delimiter := strings.TrimSpace(scanner.Text())

	var frontmatter strings.Builder
	// read frontmatter until the second delimiter :)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == delimiter {
			break
		}
		frontmatter.WriteString(line + "\n")
	}

	if frontmatter.Len() > 0 {
		if _, err := toml.Decode(frontmatter.String(), &p.Meta); err != nil {
			log.Fatalf("failed to parse frontmatter: %v", err)
		}
	}

	var content strings.Builder
	for scanner.Scan() {
		content.WriteString(scanner.Text() + "\n")
	}

	p.Content = content.String()

	return nil
}

func (p *Page) WriteHTML(text string) (string, error) {
	md := goldmark.New(goldmark.WithRendererOptions(html.WithUnsafe()))
	var buf bytes.Buffer
	if err := md.Convert([]byte(text), &buf); err != nil {
		return "", err
	}

	return buf.String(), nil
}

// isSectionPost reports whether relPath is a post inside a section subdirectory
// (blog/, bsd/, ...): false for root-level standalone pages and for index.md lists.
func isSectionPost(relPath string) bool {
	relPath = filepath.ToSlash(relPath)
	return strings.Contains(relPath, "/") && filepath.Base(relPath) != "index.md"
}

func generateRSS(pages []Page) error {
	// enabled defaults to true; only an explicit enabled=false turns the feed off.
	if conf.RSS.Enabled != nil && !*conf.RSS.Enabled {
		return nil
	}

	// Allowlist: when section is non-empty, only the listed sections appear in RSS.
	// An empty/omitted list means every section is included.
	allowed := make(map[string]bool, len(conf.RSS.Section))
	for _, s := range conf.RSS.Section {
		allowed[s] = true
	}
	restrict := len(allowed) > 0

	var posts []Page
	for _, page := range pages {
		relPath, _ := filepath.Rel("content", page.FilePath)
		relPath = filepath.ToSlash(relPath)
		if !isSectionPost(relPath) {
			continue
		}
		section := strings.SplitN(relPath, "/", 2)[0]
		if restrict && !allowed[section] {
			continue
		}
		posts = append(posts, page)
	}
	sort.Slice(posts, func(i, j int) bool {
		di, _ := posts[i].Meta["date"].(time.Time)
		dj, _ := posts[j].Meta["date"].(time.Time)
		return di.After(dj)
	})

	if len(posts) > 20 {
		posts = posts[:20]
	}
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	buf.WriteString(`<rss version="2.0"><channel>`)
	buf.WriteString(fmt.Sprintf(`<title>%s</title>`, conf.Main.Title))
	buf.WriteString(fmt.Sprintf(`<link>%s</link>`, conf.Main.Url))
	buf.WriteString(`<description>Recent posts</description>`)

	for _, post := range posts {
		title, _ := post.Meta["title"].(string)
		date, _ := post.Meta["date"].(time.Time)
		url := strings.TrimRight(conf.Main.Url, "/") + post.URL

		buf.WriteString(`<item>`)
		buf.WriteString(fmt.Sprintf(`<title>%s</title>`, title))
		buf.WriteString(fmt.Sprintf(`<link>%s</link>`, url))
		buf.WriteString(fmt.Sprintf(`<pubDate>%s</pubDate>`, date.Format(time.RFC1123Z)))
		buf.WriteString(fmt.Sprintf(`<guid>%s</guid>`, url))
		buf.WriteString(`</item>`)
	}

	buf.WriteString(`</channel></rss>`)

	outpath := filepath.Join(conf.Main.Output, "index.xml")
	return os.WriteFile(outpath, buf.Bytes(), 0644)
}

func generateSearchIndex(pages []Page) error {
	var entries []SearchEntry

	for _, page := range pages {
		relPath, _ := filepath.Rel("content", page.FilePath)
		if !isSectionPost(relPath) {
			continue
		}

		title, _ := page.Meta["title"].(string)

		dateStr := ""
		if d, ok := page.Meta["date"].(time.Time); ok {
			dateStr = d.Format("2006-01-02")
		}
		url := page.URL

		entries = append(entries, SearchEntry{
			Title:   title,
			URL:     url,
			Date:    dateStr,
			Content: page.Content,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Date > entries[j].Date
	})

	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}

	outpath := filepath.Join(conf.Main.Output, "search-index.json")
	return os.WriteFile(outpath, data, 0644)
}

func generateSitemap(pages []Page) error {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	buf.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)

	base := strings.TrimRight(conf.Main.Url, "/")

	for _, page := range pages {
		loc := base + page.URL

		buf.WriteString("<url><loc>")
		if err := xml.EscapeText(&buf, []byte(loc)); err != nil {
			return err
		}
		buf.WriteString("</loc>")

		if d, ok := page.Meta["date"].(time.Time); ok {
			buf.WriteString("<lastmod>")
			buf.WriteString(d.Format("2006-01-02"))
			buf.WriteString("</lastmod>")
		}

		buf.WriteString("</url>")
	}

	buf.WriteString("</urlset>")

	outpath := filepath.Join(conf.Main.Output, "sitemap.xml")
	return os.WriteFile(outpath, buf.Bytes(), 0644)
}
