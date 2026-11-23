package web

import (
	"context"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

// LinkClient is the connecting side of a link for a program that is not a
// gtd server itself: the agent runner (`gtd agent`). It reaches the gtd
// server the link's code came from, by that server's URL, and may do there
// what the link's token may: collect from its outbox, and deliver captures
// and notes.
//
// A code with a sealing key ("gtd_…~<key>", what a running daemon hands
// out) is used through the seal, like a linked server's (linkhttp.go): the
// token and everything else stay unread on the way, and the first use pins
// the token to this client's key. A bare token is sent as it is, over https
// or to this machine only.
type LinkClient struct {
	link Link
	conn *linkConn
}

// NewLinkClient makes a client for the gtd at rawURL with a link's code. key
// is this program's own sealing key; it must stay the same between runs,
// because the server accepts the code from the first key only.
func NewLinkClient(rawURL, code string, key *[32]byte) (*LinkClient, error) {
	u, err := cleanLinkURL(rawURL)
	if err != nil {
		return nil, err
	}
	c := &LinkClient{link: Link{Name: "gtd", URL: u}}
	if c.link.Token, c.link.PeerKey = splitCode(code); !strings.HasPrefix(c.link.Token, "gtd_") {
		return nil, &keyError{http.StatusBadRequest, "link.token", "token"}
	}
	if c.link.PeerKey != "" {
		c.conn, err = sealedConn(&c.link, key)
		return c, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	c.conn = &linkConn{link: &c.link, base: u, http: &http.Client{Transport: tr, Timeout: 2 * time.Minute}, close: tr.CloseIdleConnections}
	return c, nil
}

// Do sends one API request, such as GET /api/v1/outbox, and returns the
// answer's body. Anything but a 200 is an error.
func (c *LinkClient) Do(method, path, contentType string, body io.Reader) ([]byte, error) {
	return c.conn.do(method, path, contentType, body)
}

// Close lets go of idle connections.
func (c *LinkClient) Close() { c.conn.close() }

// Wake reports on the returned channel when the server says that something
// was put into the outbox. It keeps the link's WebSocket open, and opens it
// again when it breaks, until ctx ends. Nothing depends on it: where the
// WebSocket cannot be opened, the channel stays silent and the caller's own
// regular look remains.
func (c *LinkClient) Wake(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	tell := func() {
		select {
		case out <- struct{}{}:
		default:
		}
	}
	go func() {
		wait := 5 * time.Second
		for ctx.Err() == nil {
			if ws, err := openWake(ctx, c.conn, c.link); err == nil {
				wait = 5 * time.Second
				stop := context.AfterFunc(ctx, func() { ws.Close() })
				tell() // what was put there while nobody listened
				for {
					var msg string
					ws.SetReadDeadline(time.Now().Add(3 * wakePing))
					if websocket.Message.Receive(ws, &msg) != nil {
						break
					}
					if msg == "wake" {
						tell()
					}
				}
				stop()
				ws.Close()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(2*wait, 5*time.Minute)
		}
	}()
	return out
}
