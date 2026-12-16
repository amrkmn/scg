package known

import "testing"

func TestKnownBucketsScoop060URLs(t *testing.T) {
	wantURLs := map[string]string{
		"nirsoft":      "https://github.com/ScoopInstaller/Nirsoft",
		"sysinternals": "https://github.com/ScoopInstaller/Sysinternals",
		"games":        "https://github.com/ScoopInstaller/Games",
	}

	for name, want := range wantURLs {
		if got := GetKnownBucket(name); got != want {
			t.Errorf("GetKnownBucket(%q) = %q, want %q", name, got, want)
		}
	}

	all := GetAllKnownBuckets()
	if len(all) != len(KnownBuckets) {
		t.Fatalf("GetAllKnownBuckets() count = %d, want %d", len(all), len(KnownBuckets))
	}
	for _, b := range all {
		if b.Name == "" || b.Source == "" {
			t.Errorf("invalid known bucket entry: %+v", b)
		}
	}
}
