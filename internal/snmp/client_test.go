package snmp

// This file exercises client behavior so refactors preserve the documented contract.

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/lollinoo/theia/internal/domain"
)

func TestNewClient_V2c(t *testing.T) {
	creds := domain.SNMPCredentials{
		Version: domain.SNMPVersionV2c,
		V2c: &domain.SNMPv2cCredentials{
			Community: "public",
		},
	}

	c, err := NewClient("10.0.0.1", creds, 2*time.Second, 1)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	if c.snmp.Target != "10.0.0.1" {
		t.Errorf("expected target 10.0.0.1, got %s", c.snmp.Target)
	}
	if c.snmp.Version != gosnmp.Version2c {
		t.Errorf("expected Version2c, got %v", c.snmp.Version)
	}
	if c.snmp.Community != "public" {
		t.Errorf("expected community 'public', got %s", c.snmp.Community)
	}
	if c.snmp.Timeout != 2*time.Second {
		t.Errorf("expected timeout 2s, got %v", c.snmp.Timeout)
	}
	if c.snmp.Retries != 1 {
		t.Errorf("expected retries 1, got %d", c.snmp.Retries)
	}
	if c.snmp.MaxRepetitions != defaultMaxRepetitions {
		t.Errorf("expected max repetitions %d, got %d", defaultMaxRepetitions, c.snmp.MaxRepetitions)
	}
}

func TestNewClient_V3(t *testing.T) {
	creds := domain.SNMPCredentials{
		Version: domain.SNMPVersionV3,
		V3: &domain.SNMPv3Credentials{
			Username:      "admin",
			AuthProtocol:  "SHA",
			AuthPassword:  "auth1234",
			PrivProtocol:  "AES",
			PrivPassword:  "priv1234",
			SecurityLevel: "authPriv",
		},
	}

	c, err := NewClient("10.0.0.2", creds, 5*time.Second, 3)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	if c.snmp.Version != gosnmp.Version3 {
		t.Errorf("expected Version3, got %v", c.snmp.Version)
	}

	if c.snmp.MsgFlags != gosnmp.AuthPriv {
		t.Errorf("expected AuthPriv flag, got %v", c.snmp.MsgFlags)
	}

	usm, ok := c.snmp.SecurityParameters.(*gosnmp.UsmSecurityParameters)
	if !ok {
		t.Fatalf("expected SecurityParameters to be UsmSecurityParameters")
	}

	if usm.UserName != "admin" {
		t.Errorf("expected user 'admin', got %s", usm.UserName)
	}
	if usm.AuthenticationProtocol != gosnmp.SHA {
		t.Errorf("expected SHA auth protocol")
	}
	if usm.AuthenticationPassphrase != "auth1234" {
		t.Errorf("expected auth passphrase 'auth1234'")
	}
	if usm.PrivacyProtocol != gosnmp.AES {
		t.Errorf("expected AES priv protocol")
	}
	if usm.PrivacyPassphrase != "priv1234" {
		t.Errorf("expected priv passphrase 'priv1234'")
	}
}

func TestNewClient_Invalid(t *testing.T) {
	// Missing V2c config
	_, err := NewClient("10.0.0.3", domain.SNMPCredentials{Version: domain.SNMPVersionV2c}, 0, 0)
	if err == nil {
		t.Error("expected error for missing v2c credentials")
	}

	// Missing V3 config
	_, err = NewClient("10.0.0.4", domain.SNMPCredentials{Version: domain.SNMPVersionV3}, 0, 0)
	if err == nil {
		t.Error("expected error for missing v3 credentials")
	}
}

func TestClientBulkWalkDoesNotFallbackToWalkAfterTimeout(t *testing.T) {
	t.Parallel()

	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	defer listener.Close()

	creds := domain.SNMPCredentials{
		Version: domain.SNMPVersionV2c,
		V2c:     &domain.SNMPv2cCredentials{Community: "public"},
	}
	client, err := NewClient("127.0.0.1", creds, 20*time.Millisecond, 0)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.snmp.Port = uint16(listener.LocalAddr().(*net.UDPAddr).Port)
	if err := client.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	_, err = client.BulkWalk(OidIfTable)
	if err == nil {
		t.Fatal("BulkWalk error = nil, want timeout")
	}

	if got := drainUDPPackets(t, listener); got != 1 {
		t.Fatalf("SNMP request packets = %d, want 1 without Walk fallback after timeout", got)
	}
}

func TestClientBulkWalkEachDoesNotFallbackToWalkAfterTimeout(t *testing.T) {
	t.Parallel()

	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	defer listener.Close()

	creds := domain.SNMPCredentials{
		Version: domain.SNMPVersionV2c,
		V2c:     &domain.SNMPv2cCredentials{Community: "public"},
	}
	client, err := NewClient("127.0.0.1", creds, 20*time.Millisecond, 0)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.snmp.Port = uint16(listener.LocalAddr().(*net.UDPAddr).Port)
	if err := client.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	responded := respondToFirstSNMPRequest(t, listener, []gosnmp.SnmpPDU{
		{Name: OidIfTable + ".1.1", Type: gosnmp.Integer, Value: 1},
	})

	var visited []gosnmp.SnmpPDU
	err = client.BulkWalkEach(OidIfTable, func(pdu gosnmp.SnmpPDU) error {
		visited = append(visited, pdu)
		return nil
	})

	if err == nil {
		t.Fatal("BulkWalkEach error = nil, want timeout")
	}
	if len(visited) != 1 {
		t.Fatalf("visited PDUs = %d, want partial PDU before timeout", len(visited))
	}
	if err := <-responded; err != nil {
		t.Fatalf("SNMP response helper: %v", err)
	}
	if got := 1 + drainUDPPackets(t, listener); got != 2 {
		t.Fatalf("SNMP request packets = %d, want 2 without Walk fallback after partial timeout", got)
	}
}

func TestClientBulkWalkEachCallbackErrorStopsWithoutFallback(t *testing.T) {
	t.Parallel()

	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	defer listener.Close()

	creds := domain.SNMPCredentials{
		Version: domain.SNMPVersionV2c,
		V2c:     &domain.SNMPv2cCredentials{Community: "public"},
	}
	client, err := NewClient("127.0.0.1", creds, 20*time.Millisecond, 0)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.snmp.Port = uint16(listener.LocalAddr().(*net.UDPAddr).Port)
	if err := client.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	responded := respondToFirstSNMPRequest(t, listener, []gosnmp.SnmpPDU{
		{Name: OidIfTable + ".1.1", Type: gosnmp.Integer, Value: 1},
	})

	sentinel := errors.New("stop walking")
	var visited int
	err = client.BulkWalkEach(OidIfTable, func(pdu gosnmp.SnmpPDU) error {
		visited++
		return sentinel
	})

	if !errors.Is(err, sentinel) {
		t.Fatalf("BulkWalkEach error = %v, want sentinel", err)
	}
	if visited != 1 {
		t.Fatalf("visited PDUs = %d, want 1", visited)
	}
	if err := <-responded; err != nil {
		t.Fatalf("SNMP response helper: %v", err)
	}
	if got := 1 + drainUDPPackets(t, listener); got != 1 {
		t.Fatalf("SNMP request packets = %d, want 1 without Walk fallback after callback error", got)
	}
}

func TestClientGetPropagatesNoSuchNameErrorAndAllowsUptimeFallback(t *testing.T) {
	t.Parallel()

	listener, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	defer listener.Close()

	creds := domain.SNMPCredentials{
		Version: domain.SNMPVersionV2c,
		V2c:     &domain.SNMPv2cCredentials{Community: "public"},
	}
	client, err := NewClient("127.0.0.1", creds, 200*time.Millisecond, 0)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.snmp.Port = uint16(listener.LocalAddr().(*net.UDPAddr).Port)
	if err := client.Connect(); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer client.Close()

	// 1. Direct Client.Get must surface gosnmp.NoSuchName instead of returning nil error.
	responded := respondToSNMPRequests(t, listener, []snmpScriptedResponse{
		{
			errStatus: gosnmp.NoSuchName,
			errIndex:  1,
			pdus: []gosnmp.SnmpPDU{
				{Name: OidHrSystemUptime, Type: gosnmp.Null},
				{Name: OidSysUpTime, Type: gosnmp.Null},
			},
		},
	})
	_, err = client.Get([]string{OidHrSystemUptime, OidSysUpTime})
	if err == nil {
		t.Fatal("Client.Get error = nil, want NoSuchName error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "nosuchname") || !strings.Contains(err.Error(), "index 1") {
		t.Fatalf("Client.Get error = %q, want NoSuchName with index 1", err.Error())
	}
	if helperErr := <-responded; helperErr != nil {
		t.Fatalf("SNMP response helper: %v", helperErr)
	}

	// 2. End-to-end pollUptimeSecs with real *Client retries [sysUpTime] after NoSuchName.
	responded = respondToSNMPRequests(t, listener, []snmpScriptedResponse{
		{
			errStatus: gosnmp.NoSuchName,
			errIndex:  1,
			pdus: []gosnmp.SnmpPDU{
				{Name: OidHrSystemUptime, Type: gosnmp.Null},
				{Name: OidSysUpTime, Type: gosnmp.Null},
			},
		},
		{
			errStatus: gosnmp.NoError,
			pdus: []gosnmp.SnmpPDU{
				{Name: OidSysUpTime, Type: gosnmp.TimeTicks, Value: uint32(4500)},
			},
		},
	})
	got, err := pollUptimeSecs(client, OidHrSystemUptime, OidSysUpTime)
	if err != nil {
		t.Fatalf("pollUptimeSecs() error = %v", err)
	}
	if got == nil || *got != 45 {
		t.Fatalf("pollUptimeSecs() = %v, want 45", got)
	}
	if helperErr := <-responded; helperErr != nil {
		t.Fatalf("SNMP response helper: %v", helperErr)
	}
}

type snmpScriptedResponse struct {
	errStatus gosnmp.SNMPError
	errIndex  uint8
	pdus      []gosnmp.SnmpPDU
}

func respondToSNMPRequests(t *testing.T, listener *net.UDPConn, responses []snmpScriptedResponse) <-chan error {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 2048)
		for _, resp := range responses {
			if err := listener.SetReadDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
				done <- err
				return
			}
			n, addr, err := listener.ReadFromUDP(buf)
			if err != nil {
				done <- err
				return
			}
			request, err := gosnmp.Default.UnmarshalTrap(buf[:n], false)
			if err != nil {
				done <- err
				return
			}

			packet := &gosnmp.SnmpPacket{
				Version:    gosnmp.Version2c,
				Community:  "public",
				PDUType:    gosnmp.GetResponse,
				RequestID:  request.RequestID,
				Error:      resp.errStatus,
				ErrorIndex: resp.errIndex,
				Variables:  resp.pdus,
			}
			encoded, err := packet.MarshalMsg()
			if err != nil {
				done <- err
				return
			}
			if _, err := listener.WriteToUDP(encoded, addr); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	return done
}

func respondToFirstSNMPRequest(t *testing.T, listener *net.UDPConn, pdus []gosnmp.SnmpPDU) <-chan error {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 2048)
		if err := listener.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
			done <- err
			return
		}
		n, addr, err := listener.ReadFromUDP(buf)
		if err != nil {
			done <- err
			return
		}
		request, err := gosnmp.Default.UnmarshalTrap(buf[:n], false)
		if err != nil {
			done <- err
			return
		}

		packet := &gosnmp.SnmpPacket{
			Version:   gosnmp.Version2c,
			Community: "public",
			PDUType:   gosnmp.GetResponse,
			RequestID: request.RequestID,
			Error:     gosnmp.NoError,
			Variables: pdus,
		}
		response, err := packet.MarshalMsg()
		if err != nil {
			done <- err
			return
		}
		_, err = listener.WriteToUDP(response, addr)
		done <- err
	}()
	return done
}

func drainUDPPackets(t *testing.T, listener *net.UDPConn) int {
	t.Helper()

	count := 0
	buf := make([]byte, 2048)
	for {
		if err := listener.SetReadDeadline(time.Now().Add(10 * time.Millisecond)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		if _, _, err := listener.ReadFromUDP(buf); err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				return count
			}
			t.Fatalf("ReadFromUDP: %v", err)
		}
		count++
	}
}
