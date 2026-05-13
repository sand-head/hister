// SPDX-License-Identifier: AGPL-3.0-or-later

// Package bluesky provides an extractor that splits a Bluesky feed page
// into individual post documents.
package bluesky

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/asciimoo/hister/config"
	"github.com/asciimoo/hister/server/document"
	"github.com/asciimoo/hister/server/extractor/urlutil"
	"github.com/asciimoo/hister/server/sanitizer"
	"github.com/asciimoo/hister/server/types"

	"github.com/PuerkitoBio/goquery"
	"github.com/rs/zerolog/log"
	"golang.org/x/net/html"
)

type BlueskyExtractor struct {
	cfg *config.Extractor
}

func (e *BlueskyExtractor) Name() string {
	return "Bluesky"
}

func (e *BlueskyExtractor) Description() string {
	return "Extracts posts as individual documents from Bluesky."
}

func (e *BlueskyExtractor) GetConfig() *config.Extractor {
	if e.cfg == nil {
		return &config.Extractor{
			Enable:  true,
			Options: map[string]any{},
		}
	}
	return e.cfg
}

func (e *BlueskyExtractor) SetConfig(c *config.Extractor) error {
	e.cfg = c
	return nil
}

// Match returns true for Bluesky feed pages and previously extracted posts.
func (e *BlueskyExtractor) Match(d *document.Document) bool {
	if strings.Contains(d.HTML, `data-testid="HomeScreen"`) {
		return true
	}
	if d.Metadata != nil && d.Metadata["type"] == "post" {
		return true
	}
	return false
}

// Extract splits a Bluesky feed page into one document per post.
func (e *BlueskyExtractor) Extract(d *document.Document) (types.ExtractorState, error) {
	if d.Metadata != nil && d.Metadata["type"] == "post" {
		return types.ExtractorStop, nil
	}
	d.SkipIndexing = true
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(d.HTML))
	if err != nil {
		return types.ExtractorContinue, nil
	}

	pu, err := url.Parse(d.URL)
	if err != nil {
		return types.ExtractorContinue, nil
	}

	doc.Find(`[data-testid^="feedItem-by-"]`).Each(func(_ int, s *goquery.Selection) {
		c := s.Find(`[data-testid="postText"]`)
		unwrapMentions(c)
		preserveLineBreaks(c)
		urlutil.RewriteURLs(c, pu)
		// The timestamp link contains the permalink to the individual post.
		var postURL string
		s.Find(`a[data-tooltip]`).Each(func(_ int, a *goquery.Selection) {
			if href, exists := a.Attr("href"); exists && strings.Contains(href, "/post/") {
				postURL = urlutil.ResolveURL(pu, href)
			}
		})
		if postURL == "" {
			log.Debug().Msg("Failed to find URL for post")
			return
		}
		h, err := c.Html()
		if err != nil {
			log.Debug().Msg("Failed to extract HTML for post")
			return
		}
		// The first "View profile" link is the bold display name.
		displayName := s.Find(`a[aria-label="View profile"]`).First().Text()
		td := &document.Document{
			URL:    postURL,
			Title:  "Bluesky post: " + strings.TrimSpace(displayName),
			Text:   c.Text(),
			HTML:   h,
			UserID: d.UserID,
			Metadata: map[string]any{
				"type": "post",
			},
		}
		d.ExtraDocuments = append(d.ExtraDocuments, td)
	})

	return types.ExtractorStop, nil
}

// unwrapMentions removes <div> wrappers that Bluesky places around
// mention links, keeping them inline in the text flow.
func unwrapMentions(s *goquery.Selection) {
	var unwrap func(*html.Node)
	unwrap = func(n *html.Node) {
		var next *html.Node
		for c := n.FirstChild; c != nil; c = next {
			next = c.NextSibling
			if c.Type == html.ElementNode && c.Data == "div" {
				unwrap(c)
				for c.FirstChild != nil {
					child := c.FirstChild
					c.RemoveChild(child)
					n.InsertBefore(child, c)
				}
				n.RemoveChild(c)
			}
		}
	}
	for _, node := range s.Nodes {
		unwrap(node)
	}
}

// preserveLineBreaks replaces literal \n in text nodes with <br>
// elements so that line breaks survive rendering without Bluesky's CSS.
func preserveLineBreaks(s *goquery.Selection) {
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		var next *html.Node
		for c := n.FirstChild; c != nil; c = next {
			next = c.NextSibling
			if c.Type == html.TextNode && strings.Contains(c.Data, "\n") {
				parts := strings.Split(c.Data, "\n")
				for i, part := range parts {
					if i > 0 {
						n.InsertBefore(&html.Node{
							Type: html.ElementNode,
							Data: "br",
						}, c)
					}
					n.InsertBefore(&html.Node{
						Type: html.TextNode,
						Data: part,
					}, c)
				}
				n.RemoveChild(c)
			} else if c.Type == html.ElementNode {
				walk(c)
			}
		}
	}
	for _, node := range s.Nodes {
		walk(node)
	}
}

// Preview renders a Bluesky post for the preview panel.
func (e *BlueskyExtractor) Preview(d *document.Document) (types.PreviewResponse, types.ExtractorState, error) {
	// TODO enhance the post preview
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(d.HTML))
	if err != nil {
		return types.PreviewResponse{}, types.ExtractorContinue, err
	}

	var b strings.Builder

	// --- Title -----------------------------------------------------------
	if title := strings.TrimSpace(doc.Find("h1").First().Text()); title != "" {
		fmt.Fprintf(&b, "<h2>%s</h2>\n", title)
	}
	b.WriteString(d.HTML)

	// Always sanitize HTML before returning it to strip scripts, event
	// handlers, and other potentially unsafe markup.
	return types.PreviewResponse{
		Content: sanitizer.SanitizeHTML(b.String()),
	}, types.ExtractorStop, nil
}
