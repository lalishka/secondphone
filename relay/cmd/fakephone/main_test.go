package main

import "testing"

func TestCertificatesAreStagingUnlessAskedOtherwise(t *testing.T) {
	if directory(false) != stagingURL {
		t.Fatal("a plain run must not use up the production limit")
	}
	if directory(true) != "" {
		t.Fatal("-production must use the phone's own directory")
	}
}
