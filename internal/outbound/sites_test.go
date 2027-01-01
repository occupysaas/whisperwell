package outbound

import (
	"fmt"
	"testing"
)

func TestReadSites(t *testing.T) {
	sites, err := ReadSites(" https://Issues.example.com/, http://10.0.0.5:8080 ,")
	if err != nil || fmt.Sprint(sites) != "[https://issues.example.com:443 http://10.0.0.5:8080]" {
		t.Errorf("%v %v", sites, err)
	}
	for _, bad := range []string{"issues.example.com", "ftp://example.com", "https://example.com/path", "https://me@example.com", "https://", "https://example.com?x"} {
		if _, err := ReadSites(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
