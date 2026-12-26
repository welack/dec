package main

import (
	"flag"
	"fmt"
	"github.com/BurntSushi/toml"
	"html/template"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var conf Config
var p Page
var t Template

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: dec <command> [flags]")
		fmt.Fprintln(os.Stderr, "see \"dec help\" for further information")
		os.Exit(1)
	}

	if _, err := toml.DecodeFile("dec.toml", &conf); err != nil {
		log.Fatal(err)
	}

	switch os.Args[1] {
	case "live":
		live()

	case "build":
		buildCmd := flag.NewFlagSet("build", flag.ExitOnError)
		draft := buildCmd.Bool("draft", false, "")
		configPath := buildCmd.String("config", "", "config file")
		buildCmd.Parse(os.Args[2:])

		if *configPath != "" {
			if _, err := toml.DecodeFile(*configPath, &conf); err != nil {
				log.Fatal(err)
			}
		}

		if conf.Main.Amount <= 0 {
			conf.Main.Amount = 10
		}

		pages := p.build(*draft)
		if err := indexBuild(pages); err != nil {
			log.Printf("index build error: %v", err)
		}
		generateRSS(pages)
		if err := generateSitemap(pages); err != nil {
			log.Printf("sitemap error: %v", err)
		}
		if err := generateSearchIndex(pages); err != nil {
			log.Printf("search index error: %v", err)
		}
		if err := buildSearchPage(); err != nil {
			log.Printf("search page error: %v", err)
		}

		fmt.Println("building site...")

	case "help":
		fmt.Println("help - list of commands")
		fmt.Println("build - build the site")
		fmt.Println("live - temporary web server on port 1204")
	default:
		fmt.Fprintln(os.Stderr, "usage: dec <command> [flags]")
		fmt.Fprintln(os.Stderr, "see \"dec help\" for further information")
		os.Exit(1)
	}
}

func (p *Page) build(draft bool) []Page {
	os.RemoveAll(conf.Main.Output)
	os.MkdirAll(conf.Main.Output, 0755)
	if err := os.CopyFS(conf.Main.Output, os.DirFS("static")); err != nil {
		log.Printf("failed to copy static files: %v", err)
	}

	var pages []Page

	err := filepath.WalkDir("content", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}

		var page Page
		page.FilePath = path

		if err := page.parse(path); err != nil {
			log.Printf("skip %s: %v", path, err)
			return nil
		}

		if isDraft, ok := page.Meta["draft"].(bool); ok && isDraft && !draft {
			return nil
		}

		relPath, _ := filepath.Rel("content", page.FilePath)
		relPath = filepath.ToSlash(relPath)
		noExt := strings.TrimSuffix(relPath, ".md")
		base := filepath.Base(noExt)

		var urlPath, outpath string
		if base == "index" {
			if dir := filepath.Dir(noExt); dir == "." {
				urlPath = "/"
				outpath = filepath.Join(conf.Main.Output, "index.html")
			} else {
				urlPath = "/" + filepath.ToSlash(dir) + "/"
				outpath = filepath.Join(conf.Main.Output, filepath.FromSlash(dir), "index.html")
			}
		} else {
			urlPath = "/" + noExt + "/"
			outpath = filepath.Join(conf.Main.Output, filepath.FromSlash(noExt), "index.html")
		}
		page.URL = urlPath
		htmlContent, err := page.WriteHTML(page.Content)
		if err != nil {
			log.Printf("%s: %v", path, err)
			return nil
		}

		if err := t.render("layouts/single.html", "layouts/header.html",
			"layouts/footer.html", outpath, htmlContent, &page); err != nil {
			log.Printf("render error %s: %v", path, err)
		}
		pages = append(pages, page)
		return nil
	})
	if err != nil {
		log.Printf("%v", err)
	}
	return pages
}

func buildSearchPage() error {
	funcMap := template.FuncMap{
		"dateFormat": func(format string, t time.Time) string { return t.Format(format) },
		"now":        func() time.Time { return time.Now() },
		"dict": func(vals ...interface{}) map[string]interface{} {
			m := map[string]interface{}{}
			for i := 0; i+1 < len(vals); i += 2 {
				m[vals[i].(string)] = vals[i+1]
			}
			return m
		},
		"hasPrefix": strings.HasPrefix,
	}

	tmpl, err := template.New("search.html").Funcs(funcMap).ParseFiles("layouts/search.html", "layouts/header.html")
	if err != nil {
		return fmt.Errorf("failed to parse template: %w", err)
	}

	data := struct {
		Site        Site
		Submenu     []SubmenuConfig
		Theme       template.HTML
		Title       string
		Description string
		Canonical   string
		URL         string
	}{
		Site: Site{
			Title:       conf.Main.Title,
			Subtitle:    conf.Main.Subtitle,
			Description: conf.Main.Description,
			URL:         strings.TrimRight(conf.Main.Url, "/"),
		},
		Submenu:     conf.Submenu,
		Theme:       themeStyle(),
		Title:       "Search - " + conf.Main.Title,
		Description: "Search posts on " + conf.Main.Title,
		Canonical:   canonicalURL("/search/"),
		URL:         "/search/",
	}

	outpath := filepath.Join(conf.Main.Output, "search", "index.html")
	if err := os.MkdirAll(filepath.Dir(outpath), 0755); err != nil {
		return err
	}

	outFile, err := os.Create(outpath)
	if err != nil {
		return err
	}
	defer outFile.Close()

	return tmpl.Execute(outFile, data)
}

func indexBuild(pages []Page) error {
	sort.Slice(pages, func(i, j int) bool {
		di, oki := pages[i].Meta["date"].(time.Time)
		dj, okj := pages[j].Meta["date"].(time.Time)
		if !oki || !okj {
			return false
		}
		return di.After(dj)
	})

	// Sections that ship their own index.md are rendered as normal pages;
	// do not overwrite their index.html with an auto-generated list.
	hasIndex := map[string]bool{}
	for _, page := range pages {
		rel, _ := filepath.Rel("content", page.FilePath)
		rel = filepath.ToSlash(rel)
		if filepath.Base(rel) == "index.md" {
			if dir := filepath.Dir(rel); dir != "." {
				hasIndex[dir] = true
			}
		}
	}

	// Group posts by top-level content section (blog, bsd, ...).
	sections := map[string][]Post{}
	var order []string
	for _, page := range pages {
		rel, _ := filepath.Rel("content", page.FilePath)
		rel = filepath.ToSlash(rel)
		if filepath.Base(rel) == "index.md" {
			continue
		}
		parts := strings.SplitN(rel, "/", 2)
		if len(parts) < 2 {
			continue // root-level standalone page (about.md, now.md)
		}
		section := parts[0]
		if hasIndex[section] {
			continue
		}

		title, _ := page.Meta["title"].(string)
		date, _ := page.Meta["date"].(time.Time)
		if _, ok := sections[section]; !ok {
			order = append(order, section)
		}
		sections[section] = append(sections[section], Post{
			Title: title,
			Date:  date.Format("2006-01-02"),
			URL:   page.URL,
		})
	}
	sort.Strings(order)

	funcMap := template.FuncMap{
		"dateFormat": func(format string, t time.Time) string { return t.Format(format) },
		"now":        func() time.Time { return time.Now() },
		"dict": func(vals ...interface{}) map[string]interface{} {
			m := map[string]interface{}{}
			for i := 0; i+1 < len(vals); i += 2 {
				m[vals[i].(string)] = vals[i+1]
			}
			return m
		},
		"hasPrefix": strings.HasPrefix,
	}

	tmpl, err := template.New("list.html").Funcs(funcMap).ParseFiles("layouts/list.html", "layouts/header.html")
	if err != nil {
		return fmt.Errorf("failed to parse template: %w", err)
	}

	amount := conf.Main.Amount
	desc := conf.Main.Description
	if strings.TrimSpace(desc) == "" {
		desc = conf.Main.Subtitle
	}
	site := Site{
		Title:       conf.Main.Title,
		Subtitle:    conf.Main.Subtitle,
		Description: conf.Main.Description,
		URL:         strings.TrimRight(conf.Main.Url, "/"),
	}

	for _, section := range order {
		posts := sections[section]
		totalPosts := len(posts)
		totalPages := int(math.Ceil(float64(totalPosts) / float64(amount)))
		if totalPages == 0 {
			totalPages = 1
		}

		title := section
		if title != "" {
			title = strings.ToUpper(title[:1]) + title[1:]
		}
		sectionURL := "/" + section + "/"

		for pg := 1; pg <= totalPages; pg++ {
			start := (pg - 1) * amount
			end := start + amount
			if end > totalPosts {
				end = totalPosts
			}
			pagePosts := posts[start:end]

			pagination := Pagination{
				CurrentPage: pg,
				TotalPages:  totalPages,
				HasPrev:     pg > 1,
				HasNext:     pg < totalPages,
			}
			if pagination.HasPrev {
				if pg == 2 {
					pagination.PrevURL = sectionURL
				} else {
					pagination.PrevURL = fmt.Sprintf("/%s/%d/", section, pg-1)
				}
			}
			if pagination.HasNext {
				pagination.NextURL = fmt.Sprintf("/%s/%d/", section, pg+1)
			}

			canonicalPath := sectionURL
			if pg > 1 {
				canonicalPath = fmt.Sprintf("/%s/%d/", section, pg)
			}

			data := IndexData{
				Site:        site,
				Posts:       pagePosts,
				Pagination:  pagination,
				Submenu:     conf.Submenu,
				Theme:       themeStyle(),
				Description: desc,
				Canonical:   canonicalURL(canonicalPath),
				URL:         sectionURL,
				Title:       title,
			}

			var outpath string
			if pg == 1 {
				outpath = filepath.Join(conf.Main.Output, section, "index.html")
			} else {
				outpath = filepath.Join(conf.Main.Output, section, fmt.Sprintf("%d", pg), "index.html")
			}

			if err := os.MkdirAll(filepath.Dir(outpath), 0755); err != nil {
				return fmt.Errorf("failed to create dir: %w", err)
			}
			outFile, err := os.Create(outpath)
			if err != nil {
				return fmt.Errorf("failed to create output file: %w", err)
			}
			if err := tmpl.Execute(outFile, data); err != nil {
				outFile.Close()
				return fmt.Errorf("failed to execute template: %w", err)
			}
			outFile.Close()
		}
	}

	return nil
}
