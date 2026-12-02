package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

const sampleReleasesFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="en-US">
  <id>tag:github.com,2008:https://github.com/nonbili/meronpan/releases</id>
  <title>Release notes from meronpan</title>
  <entry>
    <id>tag:github.com,2008:Repository/123/v0.1.4</id>
    <updated>2026-12-02T10:00:00+09:00</updated>
    <link rel="alternate" type="text/html" href="https://github.com/nonbili/meronpan/releases/tag/v0.1.4"/>
    <title>v0.1.4</title>
    <content type="html">&lt;table&gt;&lt;tr&gt;&lt;th&gt;Linux&lt;/th&gt;&lt;/tr&gt;&lt;tr&gt;&lt;td&gt;&lt;a href=&quot;x&quot;&gt;Download&lt;/a&gt;&lt;/td&gt;&lt;/tr&gt;&lt;/table&gt;
&lt;h2&gt;Changelogs&lt;/h2&gt;
&lt;ul&gt;
&lt;li&gt;Add translation
  tabs&lt;/li&gt;
&lt;li&gt;Reorder &lt;code&gt;tabs&lt;/code&gt; by dragging&lt;/li&gt;
&lt;/ul&gt;
&lt;p&gt;&lt;strong&gt;Full Changelog&lt;/strong&gt;: &lt;a href=&quot;y&quot;&gt;v0.1.3...v0.1.4&lt;/a&gt;&lt;/p&gt;</content>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/123/v0.1.0</id>
    <updated>2026-11-20T10:00:00+09:00</updated>
    <title>v0.1.0</title>
    <content type="html">&lt;p&gt;Initial release.&lt;/p&gt;&lt;p&gt;Full Changelog: foo&lt;/p&gt;</content>
  </entry>
  <entry>
    <id>tag:github.com,2008:Repository/123/nightly</id>
    <updated>2026-11-19T10:00:00+09:00</updated>
    <link rel="alternate" type="text/html" href="https://github.com/nonbili/meronpan/releases/tag/nightly"/>
    <content type="html">&lt;ul&gt;&lt;li&gt;skip me&lt;/li&gt;&lt;/ul&gt;</content>
  </entry>
</feed>`

func TestParseChangelogFeed(t *testing.T) {
	got, err := parseChangelogFeed([]byte(sampleReleasesFeed))
	if err != nil {
		t.Fatal(err)
	}
	want := []changelogRelease{
		{
			Version: "v0.1.4",
			Tag:     "v0.1.4",
			Date:    "2026-12-02T10:00:00+09:00",
			Notes:   []string{"Add translation tabs", "Reorder tabs by dragging"},
		},
		{
			Version: "v0.1.0",
			Tag:     "v0.1.0",
			Date:    "2026-11-20T10:00:00+09:00",
			Notes:   []string{"Initial release."},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("releases = %#v\nwant %#v", got, want)
	}
}

func TestFetchChangelog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(sampleReleasesFeed))
	}))
	defer srv.Close()

	got, err := fetchChangelog(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Tag != "v0.1.4" {
		t.Fatalf("releases = %#v", got)
	}
}

func TestFetchChangelogBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	if _, err := fetchChangelog(srv.URL); err == nil {
		t.Fatal("expected an error for a non-200 response")
	}
}
