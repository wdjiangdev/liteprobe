package probe

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWindowLoss(t *testing.T) {
	w := NewWindow(10)
	for i := 0; i < 20; i++ {
		v := 10.0
		if i%5 == 0 {
			v = -1
		}
		w.Add(v)
	}
	last, avg, loss, seq := w.Stats()
	if loss != 20 || avg != 10 || last != 10 || seq != 20 {
		t.Fatalf("stats: %v %v %v %v", last, avg, loss, seq)
	}
}

func TestTCPPingAndCheck(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	if _, err := TCPPing("127.0.0.1", port, time.Second); err != nil {
		t.Fatal(err)
	}
	if r := Check("tcp", fmt.Sprintf("127.0.0.1:%d", port), "", time.Second, false, false); !r.OK {
		t.Fatalf("tcp check: %+v", r)
	}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hello liteprobe")) }))
	defer hs.Close()
	if r := Check("http", hs.URL, "liteprobe", time.Second, false, false); !r.OK || r.Code != 200 {
		t.Fatalf("http check: %+v", r)
	}
	if r := Check("http", hs.URL, "missing", time.Second, false, false); r.OK {
		t.Fatal("keyword check should fail")
	}
	hs2 := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer hs2.Close()
	if r := Check("http", hs2.URL, "", time.Second, true, false); !r.OK || r.CertExpiry == 0 {
		t.Fatalf("tls cert expiry not read: %+v", r)
	}
}
