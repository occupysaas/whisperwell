package outbound

import (
	"net/netip"
	"testing"
)

func TestPublicAddresses(t *testing.T) {
	for _, ip := range []string{"8.8.8.8", "1.1.1.1", "172.32.0.1", "100.128.0.1", "::ffff:8.8.8.8", "2606:4700::1111", "2a00:1450::1"} {
		if !Public(netip.MustParseAddr(ip)) {
			t.Errorf("%s was refused", ip)
		}
	}
	for _, ip := range []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "100.64.0.1", "127.0.0.1", "127.9.9.9", "169.254.169.254", "172.16.0.1", "192.168.1.1", "192.0.0.8",
		"192.0.2.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::127.0.0.1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "64:ff9b::7f00:1", "64:ff9b:1::1", "100::1",
		"2001::1", "2001:db8::1", "2002:7f00:1::1", "3fff::1", "fc00::1", "fd00:ec2::254", "fe80::1", "fe80::1%eth0", "fec0::1", "ff02::1",
	} {
		if Public(netip.MustParseAddr(ip)) {
			t.Errorf("%s was accepted", ip)
		}
	}
}

func TestNetworks(t *testing.T) {
	n, err := ReadNetworks(" 10.0.0.0/8, fd00:1::/64 ,127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	for ip, listed := range map[string]bool{
		"10.1.2.3": true, "::ffff:10.1.2.3": true, "fd00:1::5": true, "127.0.0.1": true,
		"11.0.0.1": false, "fd00:2::5": false, "127.0.0.2": false, "8.8.8.8": false, "192.168.1.1": false, "::1": false,
	} {
		if n.Listed(netip.MustParseAddr(ip)) != listed {
			t.Errorf("%s: listed is not %v", ip, listed)
		}
	}
	if !n.Allows(netip.MustParseAddr("8.8.8.8")) || !n.Allows(netip.MustParseAddr("10.0.0.1")) || n.Allows(netip.MustParseAddr("192.168.1.1")) {
		t.Error("allowed are public addresses and listed networks, and nothing else")
	}
	for _, bad := range []string{"10.0.0.1", "10.0.0.1/8", "localhost", "10.0.0.0/33", "::ffff:10.0.0.0/104", "10.0.0.0/8;11.0.0.0/8"} {
		if _, err := ReadNetworks(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if n, err := ReadNetworks(""); err != nil || len(n) != 0 {
		t.Errorf("without a list: %v %v", n, err)
	}
}

// Large networks don't open the services that hand out credentials.
func TestMetadataAddresses(t *testing.T) {
	services := map[string]string{
		"169.254.169.254": "169.254.0.0/16", "::ffff:169.254.169.254": "169.254.169.254/32", "fe80::a9fe:a9fe": "fe80::/64",
		"100.100.100.200": "100.100.100.200/32", "168.63.129.16": "168.63.129.16/32", "fd00:ec2::254": "fd00:ec2::254/128",
	}
	everything, err := ReadNetworks("0.0.0.0/0,::/0,100.64.0.0/10,fd00::/8")
	if err != nil {
		t.Fatal(err)
	}
	for ip, network := range services {
		own, err := ReadNetworks(network)
		if err != nil {
			t.Fatal(err)
		}
		addr := netip.MustParseAddr(ip)
		if (Networks{}).Allows(addr) || everything.Allows(addr) {
			t.Errorf("%s was allowed", ip)
		}
		if !append(everything, own...).Allows(addr) {
			t.Errorf("%s was refused although %s is listed", ip, network)
		}
	}
	if !everything.Allows(netip.MustParseAddr("192.168.1.1")) {
		t.Error("a listed address was refused")
	}
}
