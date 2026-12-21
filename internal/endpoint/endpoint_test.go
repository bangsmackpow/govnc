package endpoint

import "testing"

func TestParseAddresses(t *testing.T) {
	cases := []struct {
		input string
		host  string
		port  int
	}{
		{"192.168.1.50", "192.168.1.50", 5900},
		{"192.168.1.50:5901", "192.168.1.50", 5901},
		{"192.168.1.50:1", "192.168.1.50", 5901},
		{"192.168.1.50::5902", "192.168.1.50", 5902},
		{"[fe80::1]", "fe80::1", 5900},
		{"[fe80::1]:5903", "fe80::1", 5903},
		{"vnc://host.example:2/", "host.example", 5902},
	}
	for _, tc := range cases {
		host, port, err := Parse(tc.input, 5900)
		if err != nil || host != tc.host || port != tc.port {
			t.Fatalf("Parse(%q) = %q,%d,%v; want %q,%d", tc.input, host, port, err, tc.host, tc.port)
		}
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	for _, input := range []string{"", "host/path", "host:70000", "[fe80::1", "foo:1:2:3"} {
		if _, _, err := Parse(input, 5900); err == nil {
			t.Fatalf("expected %q to fail", input)
		}
	}
}
