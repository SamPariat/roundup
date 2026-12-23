package middleware

import (
	"net"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/valyala/fasthttp"
)

// Addresses from the documentation ranges, plus the kind Render's proxy
// connects from.
const (
	renderProxyIP = "10.21.157.68"
	publicPeerIP  = "203.0.113.9"
	clientIP      = "198.51.100.7"
	spoofedIP     = "192.0.2.66"
)

// clientIPOf serves one request from peer through an app built with
// ClientIPConfig and returns what c.IP() saw. It drives the fasthttp handler
// directly because app.Test always connects from 0.0.0.0.
func clientIPOf(t *testing.T, peer string, headers map[string]string) string {
	t.Helper()

	app := fiber.New(ClientIPConfig())
	app.Get("/ip", func(c fiber.Ctx) error {
		return c.SendString(c.IP())
	})

	var req fasthttp.Request

	req.Header.SetMethod(fiber.MethodGet)
	req.SetRequestURI("/ip")

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	var ctx fasthttp.RequestCtx

	ctx.Init(&req, &net.TCPAddr{IP: net.ParseIP(peer)}, nil)
	app.Handler()(&ctx)

	return string(ctx.Response.Body())
}

func TestClientIPConfig(t *testing.T) {
	tests := []struct {
		name    string
		peer    string
		headers map[string]string
		want    string
	}{
		{
			name: "RenderProxyHeaderIsBelieved",
			peer: renderProxyIP,
			headers: map[string]string{
				clientIPHeader:            clientIP,
				fiber.HeaderXForwardedFor: spoofedIP + ", " + clientIP + ", 104.22.17.40",
			},
			want: clientIP,
		},
		{
			name: "PublicPeerHeadersAreIgnored",
			peer: publicPeerIP,
			headers: map[string]string{
				clientIPHeader:            spoofedIP,
				fiber.HeaderXForwardedFor: spoofedIP,
			},
			want: publicPeerIP,
		},
		{
			name:    "ForwardedForIsNeverBelieved",
			peer:    renderProxyIP,
			headers: map[string]string{fiber.HeaderXForwardedFor: spoofedIP},
			want:    renderProxyIP,
		},
		{
			name:    "NoHeaderIsThePeer",
			peer:    "172.18.0.1",
			headers: nil,
			want:    "172.18.0.1",
		},
		{
			name:    "MalformedHeaderIsThePeer",
			peer:    renderProxyIP,
			headers: map[string]string{clientIPHeader: "not-an-ip"},
			want:    renderProxyIP,
		},
		{
			name:    "SeveralValuesTakeTheRightmost",
			peer:    renderProxyIP,
			headers: map[string]string{clientIPHeader: spoofedIP + ", " + clientIP},
			want:    clientIP,
		},
		{
			name:    "ZoneIDIsThePeer",
			peer:    renderProxyIP,
			headers: map[string]string{clientIPHeader: "fe80::1%eth0"},
			want:    renderProxyIP,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, clientIPOf(t, tt.peer, tt.headers))
		})
	}
}
