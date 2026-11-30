// Temporary CI-only reverse proxy. Bind exclusively to loopback.
package main

import (
	"crypto/tls"
	"crypto/x509"
	"flag"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"
)

func backend(raw string, roots *x509.CertPool) *httputil.ReverseProxy {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() != "127.0.0.1" {
		log.Fatal("invalid loopback backend")
	}
	p := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(u)
			r.Out.Host = u.Host
			r.Out.Header.Del("X-Relay-Secret")
			r.Out.Header.Del("X-Relay-Instance")
		},
		Transport: &http.Transport{
			TLSClientConfig:       &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			ResponseHeaderTimeout: 15 * time.Second,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, e error) {
			http.Error(w, "CI backend unavailable", 502)
		},
	}
	return p
}

func main() {
	listen := flag.String("listen", "127.0.0.1:18080", "loopback listener")
	api := flag.String("api", "", "loopback API URL")
	relay := flag.String("relay", "", "loopback relay URL")
	signal := flag.String("signal", "", "optional separate loopback ICE signaling URL")
	control := flag.String("control", "", "loopback control URL")
	ca := flag.String("ca", "", "local CI CA")
	room := flag.String("room", "", "fixture room UUID")
	flag.Parse()
	if !strings.HasPrefix(*listen, "127.0.0.1:") || *room == "" {
		log.Fatal("invalid CI listener or room")
	}
	raw, err := os.ReadFile(*ca)
	if err != nil {
		log.Fatal("CA unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		log.Fatal("invalid CA")
	}
	a, r, c := backend(*api, roots), backend(*relay, roots), backend(*control, roots)
	var signalProxy *httputil.ReverseProxy
	if *signal != "" {
		signalProxy = backend(*signal, roots)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path, method := req.URL.Path, req.Method
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case path == "/ci/health" && method == http.MethodGet:
			c.ServeHTTP(w, req)
		case (path == "/ci/barrier" || path == "/ci/result") && method == http.MethodPost:
			req.Body = http.MaxBytesReader(w, req.Body, 4096)
			c.ServeHTTP(w, req)
		case path == "/relay/v1" && method == http.MethodGet:
			r.ServeHTTP(w, req)
		case path == "/signal/v1" && method == http.MethodGet && signalProxy != nil:
			signalProxy.ServeHTTP(w, req)
		case path == "/health/v1" && method == http.MethodHead:
			r.ServeHTTP(w, req)
		case (path == "/api/v1/lobby" || path == "/api/v1/network/info") && method == http.MethodGet:
			a.ServeHTTP(w, req)
		case (path == "/api/v1/network/device" || path == "/api/v1/network/snapshot" ||
			path == "/api/v1/network/disconnect" || path == "/api/v1/rooms/"+*room+"/leave") && method == http.MethodPost:
			req.Body = http.MaxBytesReader(w, req.Body, 16384)
			a.ServeHTTP(w, req)
		default:
			http.NotFound(w, req)
		}
	})
	srv := &http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32768}
	log.Fatal(srv.ListenAndServe())
}
