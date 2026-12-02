package main

// In-app changelog: fetch the GitHub releases atom feed and present each
// release as a version + date + cleaned notes. Ported from Meron's core.
//
// Release notes open with a download table, then the human-written bullets
// from metadata/changelogs, then GitHub's auto-generated notes ending in a
// "Full Changelog: <compare-url>" line. Only list items are kept (falling back
// to paragraphs for notes without a list), and the "Full Changelog" line is
// dropped, so the in-app view shows just the bullets.

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const releasesAtomURL = "https://github.com/nonbili/meronpan/releases.atom"

type changelogRelease struct {
	Version string   `json:"version"`
	Tag     string   `json:"tag"`
	Date    string   `json:"date"`
	Notes   []string `json:"notes"`
}

type changelogPayload struct {
	Releases []changelogRelease `json:"releases"`
}

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID        string     `xml:"id"`
	Updated   string     `xml:"updated"`
	Published string     `xml:"published"`
	Links     []atomLink `xml:"link"`
	Content   string     `xml:"content"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
}

func (a *App) handleChangelogCommand(command string) (any, error) {
	switch command {
	case "changelog.fetch":
		releases, err := fetchChangelog(releasesAtomURL)
		if err != nil {
			return nil, err
		}
		return changelogPayload{Releases: releases}, nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}

// fetchChangelog returns the `v*` releases in the feed, newest first (GitHub
// serves the feed in that order).
func fetchChangelog(rawURL string) ([]changelogRelease, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", updateUserAgent())
	req.Header.Set("Accept", "application/atom+xml")
	client := &http.Client{Timeout: 20 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("changelog: unexpected status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return parseChangelogFeed(body)
}

func parseChangelogFeed(body []byte) ([]changelogRelease, error) {
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("changelog: parse feed: %w", err)
	}
	releases := make([]changelogRelease, 0, len(feed.Entries))
	for _, entry := range feed.Entries {
		tag := entryTag(entry)
		if !strings.HasPrefix(tag, "v") {
			continue
		}
		date := entry.Updated
		if date == "" {
			date = entry.Published
		}
		releases = append(releases, changelogRelease{
			Version: tag,
			Tag:     tag,
			Date:    date,
			Notes:   extractNotes(entry.Content),
		})
	}
	return releases, nil
}

// entryTag reads the release tag from the entry's `.../releases/tag/<tag>`
// link, falling back to the id `tag:github.com,2008:Repository/<id>/<tag>`.
func entryTag(entry atomEntry) string {
	const marker = "/releases/tag/"
	for _, link := range entry.Links {
		if idx := strings.Index(link.Href, marker); idx >= 0 {
			tag := strings.TrimRight(link.Href[idx+len(marker):], "/")
			tag = strings.ReplaceAll(tag, "%2F", "/")
			if tag != "" {
				return tag
			}
		}
	}
	const repoMarker = "Repository/"
	if idx := strings.LastIndex(entry.ID, repoMarker); idx >= 0 {
		rest := entry.ID[idx+len(repoMarker):]
		if _, tag, ok := strings.Cut(rest, "/"); ok {
			return tag
		}
		return rest
	}
	return ""
}

// extractNotes turns release-note HTML into a flat list of bullet strings.
func extractNotes(content string) []string {
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return nil
	}
	notes := collectText(root, atom.Li)
	if len(notes) == 0 {
		notes = collectText(root, atom.P)
	}
	return notes
}

func collectText(root *html.Node, tag atom.Atom) []string {
	var out []string
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.DataAtom != tag {
			continue
		}
		line := strings.Join(strings.Fields(nodeText(n)), " ")
		if line == "" || strings.HasPrefix(line, "Full Changelog") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return b.String()
}
