package effect_test

import (
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

func TestTheLiteralArgumentRuleRefusesOneKeytabWhereverItAppears(t *testing.T) {
	cases := []struct {
		argument string
		admitted bool
	}{
		{argument: "/etc/security/keytabs/nn.keytab", admitted: false},
		{argument: "/etc/security/keytabs", admitted: false},
		{argument: "keytab", admitted: false},
		{argument: "/etc/zookeeper/conf/zoo.cfg", admitted: true},
		{argument: "/var/lib/zookeeper/myid", admitted: true},
		{argument: "127.0.0.1:2181", admitted: true},
		{argument: "sudo", admitted: false},
		{argument: "/usr/bin/sudo", admitted: false},
		{argument: "sh -c id", admitted: false},
	}

	for _, tc := range cases {
		if got := effect.LiteralArgument(tc.argument); got != tc.admitted {
			t.Fatalf("LiteralArgument(%q) = %v, want %v", tc.argument, got, tc.admitted)
		}
	}
}

func TestTheLiteralPathRuleRefusesOneKeytabWhereverItAppears(t *testing.T) {
	cases := []struct {
		path     string
		admitted bool
	}{
		{path: "/etc/security/keytabs/nn.keytab", admitted: false},
		{path: "/etc/krb5.keytab", admitted: false},
		{path: "/etc/zookeeper/conf/zoo.cfg", admitted: true},
	}

	for _, tc := range cases {
		if got := effect.LiteralPathArgument(tc.path); got != tc.admitted {
			t.Fatalf("LiteralPathArgument(%q) = %v, want %v", tc.path, got, tc.admitted)
		}
	}
}
