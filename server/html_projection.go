package server

import (
	"errors"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// textEscaper escapes only what would start markup or an entity: Bergamot's
// HTML scanner decodes named entities, not the numeric ones html.EscapeString
// uses for quotes.
var textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// parseProjection validates the minimal markup emitted by the mail client and
// rebuilds it from the tokens it accepted, so only paragraph/span structure and
// sequential numeric identifiers reach the native HTML translator, never email
// attributes, URLs, image data, or markup the tokenizer would have dropped.
// The returned text, used for language detection, keeps the projection's own
// spacing: spans carry their whitespace, and so does the text between them.
func parseProjection(source string) (projection, text string, err error) {
	invalid := errors.New("invalid HTML projection")
	if strings.ContainsRune(source, 0) {
		return "", "", invalid
	}
	z := html.NewTokenizer(strings.NewReader(source))
	const (
		root = iota
		paragraph
		span
	)
	state, nextID, paragraphSpans := root, 0, 0
	var out, plain, part strings.Builder
	for {
		switch z.Next() {
		case html.ErrorToken:
			if z.Err() == io.EOF && state == root && nextID > 0 && strings.TrimSpace(plain.String()) != "" {
				return out.String(), plain.String(), nil
			}
			return "", "", invalid
		case html.StartTagToken:
			token := z.Token()
			switch {
			case state == root && token.Data == "p" && len(token.Attr) == 0:
				state = paragraph
				paragraphSpans = 0
				out.WriteString("<p>")
			case state == paragraph && token.Data == "span" && len(token.Attr) == 1 &&
				token.Attr[0].Namespace == "" && token.Attr[0].Key == "data-i" &&
				token.Attr[0].Val == strconv.Itoa(nextID):
				state = span
				part.Reset()
				out.WriteString(`<span data-i="` + strconv.Itoa(nextID) + `">`)
			default:
				return "", "", invalid
			}
		case html.EndTagToken:
			token := z.Token()
			if len(token.Attr) != 0 {
				return "", "", invalid
			}
			switch {
			case state == span && token.Data == "span" && strings.TrimSpace(part.String()) != "":
				plain.WriteString(part.String())
				out.WriteString(textEscaper.Replace(part.String()) + "</span>")
				nextID++
				paragraphSpans++
				state = paragraph
			case state == paragraph && token.Data == "p" && paragraphSpans > 0:
				plain.WriteByte('\n')
				out.WriteString("</p>")
				state = root
			default:
				return "", "", invalid
			}
		case html.TextToken:
			value := string(z.Text())
			switch {
			case state == span:
				part.WriteString(value)
			case strings.TrimSpace(value) != "":
				return "", "", invalid
			case state == paragraph && paragraphSpans > 0:
				plain.WriteString(value)
				out.WriteString(value)
			}
		default:
			return "", "", invalid
		}
	}
}
