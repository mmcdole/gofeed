# Curated Sample Feeds

This directory holds a small, diverse set of real-world feeds trimmed to 2–3
items each, paired with their expected `gofeed/v2` JSON output
(`*.golden.json`). They are verified end-to-end by `TestSampleFeeds` and used
as benchmark and fuzz inputs.

| Sample | Format | What it exercises |
|---|---|---|
| `podcasting20_rss2.xml` | RSS 2.0 | Official Podcasting 2.0 namespace example (`podcast:*`, `itunes:*`, enclosures, `+0100` offset) |
| `gotime_podcast_rss2.xml` | RSS 2.0 | Real-world podcast (Go Time / Changelog): `itunes:*`, `podcast:*`, `content:encoded`, `atom:link`, durations |
| `wordpress_rss2.xml` | RSS 2.0 | WordPress blog: `dc:creator`, `content:encoded`, `wfw:commentRss`, `slash:comments`, `sy:*`, CDATA categories |
| `hackernews_rss2.xml` | RSS 2.0 | Classic minimal RSS 2.0 with `<comments>` and no extension namespaces |
| `zenn_jp_rss2.xml` | RSS 2.0 | Japanese UTF-8 CJK feed with `dc:creator`, `atom:link`, and image enclosures |
| `debian_rdf10.xml` | RSS 1.0 (RDF) | UTF-8 RDF 1.0 with `<?xml-stylesheet?>` PI, `rdf:Seq`, and `dc:*` |
| `slashdot_iso88591_rdf10.xml` | RSS 1.0 (RDF) | ISO-8859-1 wire encoding, `rdf:RDF`, `dc:*`, `syn:*`, `slash:*` |
| `go_blog_atom10.xml` | Atom 1.0 | The Go Blog: no XML prolog, `tag:` IDs, HTML `summary`/`content`, relative image paths |
| `github_releases_atom10.xml` | Atom 1.0 | GitHub Releases (`gofeed`): `media:thumbnail`, HTML release notes |
| `youtube_mediarss_atom10.xml` | Atom 1.0 | YouTube channel: `yt:*`, `media:group` (`media:thumbnail`, `media:content`, `media:community`) |
| `jsonfeed_10.json` | JSON Feed 1.0 | Official `jsonfeed.org` feed (deprecated singular `author`, HTML content) |
| `jsonfeed_11.json` | JSON Feed 1.1 | `inessential.com`: `authors` array with avatar, `user_comment`, `icon`, `external_url` |

To update golden snapshots after an intentional output change:

```sh
go test -run TestSampleFeeds -update .
```
