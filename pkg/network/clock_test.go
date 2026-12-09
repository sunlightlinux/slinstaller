package network

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A certificate refused for its dates says what the clock reads, and how
// to set it; any other failure says nothing of the clock.
func TestClockHintOnACertificateOutOfDate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	saved := clockNow
	t.Cleanup(func() { clockNow = saved })
	// httptest's certificate is valid from 1970 to 2084: a clock past
	// its end sees it as out of date, as a clock gone back sees a new one.
	past := time.Date(2099, 12, 31, 23, 59, 0, 0, time.UTC)
	clockNow = func() time.Time { return past }

	client := srv.Client()
	tr := client.Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.Time = func() time.Time { return past } // this system's clock
	err := verifyWith(&http.Client{Transport: tr, Timeout: 5 * time.Second}, srv.URL)
	if err == nil || !strings.Contains(err.Error(), "this system's clock reads 2099-12-31 23:59 UTC") || !strings.Contains(err.Error(), "date -u -s") {
		t.Errorf("out of date: %v", err)
	}

	// An untrusted certificate is not a clock's doing.
	plain := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{}}, Timeout: 5 * time.Second}
	if err := verifyWith(plain, srv.URL); err == nil || strings.Contains(err.Error(), "clock") {
		t.Errorf("untrusted: %v", err)
	}
	// And a good one passes.
	if err := verifyWith(srv.Client(), srv.URL); err != nil {
		t.Errorf("trusted: %v", err)
	}
}

// Only a refusal for the dates is the clock's: another reason a
// certificate is invalid says nothing of it.
func TestClockHintOnlyForDates(t *testing.T) {
	if h := clockHint(x509.CertificateInvalidError{Reason: x509.IncompatibleUsage}); h != "" {
		t.Errorf("incompatible usage: %q", h)
	}
	if h := clockHint(fmt.Errorf("get: %w", x509.CertificateInvalidError{Reason: x509.Expired})); !strings.Contains(h, "clock reads") {
		t.Errorf("expired, wrapped: %q", h)
	}
}
