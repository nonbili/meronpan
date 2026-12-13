package server

import (
	"errors"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// projectionText validates the minimal markup emitted by the mail client.
// Only paragraph/span structure and sequential numeric identifiers are sent to
// the native HTML translator, never email attributes, URLs, or image data.
func projectionText(source string) (string, error) {
	if strings.ContainsRune(source, 0) {
		return "", errors.New("invalid HTML projection")
	}
	z := html.NewTokenizer(strings.NewReader(source))
	const (
		root = iota
		paragraph
		span
	)
	state, nextID, paragraphSpans := root, 0, 0
	var text strings.Builder
	var part strings.Builder
	invalid := errors.New("invalid HTML projection")
	for {
		switch z.Next() {
		case html.ErrorToken:
			if z.Err() == io.EOF && state == root && nextID > 0 && strings.TrimSpace(text.String()) != "" {
				return text.String(), nil
			}
			return "", invalid
		case html.StartTagToken:
			token := z.Token()
			switch {
			case state == root && token.Data == "p" && len(token.Attr) == 0:
				state = paragraph
				paragraphSpans = 0
			case state == paragraph && token.Data == "span" && len(token.Attr) == 1 &&
				token.Attr[0].Namespace == "" && token.Attr[0].Key == "data-i" &&
				token.Attr[0].Val == strconv.Itoa(nextID):
				state = span
				part.Reset()
			default:
				return "", invalid
			}
		case html.EndTagToken:
			token := z.Token()
			if len(token.Attr) != 0 {
				return "", invalid
			}
			switch {
			case state == span && token.Data == "span" && strings.TrimSpace(part.String()) != "":
				text.WriteString(part.String())
				text.WriteByte(' ')
				nextID++
				paragraphSpans++
				state = paragraph
			case state == paragraph && token.Data == "p" && paragraphSpans > 0:
				text.WriteByte('\n')
				state = root
			default:
				return "", invalid
			}
		case html.TextToken:
			value := string(z.Text())
			if state == span {
				part.WriteString(value)
			} else if strings.TrimSpace(value) != "" {
				return "", invalid
			}
		default:
			return "", invalid
		}
	}
}
