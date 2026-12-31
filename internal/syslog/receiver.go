package syslog

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/victorialogs"
)

const (
	DefaultUDPAddr         = ":5514"
	DefaultTCPAddr         = ":5514"
	DefaultRecvBufferBytes = 4 << 20 // 4 MiB
	DefaultWorkers         = 4
	DefaultQueueCapacity   = 16384
	MaxFrameBytes          = 64 << 10 // 64 KiB
	MaxTCPConnections      = 256
	TCPIdleTimeout         = 60 * time.Second

	protoUDP = "udp"
	protoTCP = "tcp"

	dropReasonQueueFull       = "queue_full"
	dropReasonRateLimited     = "rate_limited"
	dropReasonUnknownIP       = "unknown_ip"
	dropReasonParseError      = "parse_error"
	dropReasonFrameTooLarge   = "frame_too_large"
	dropReasonConnectionLimit = "connection_limit"
)

// DeviceMatch holds the minimal device metadata needed to enrich ingested syslog entries.
type DeviceMatch struct {
	DeviceID string
	Hostname string
	Vendor   string
}

// DeviceLookup resolves a canonical source IP to a known device without querying the database.
type DeviceLookup interface {
	LookupDeviceByIP(ip string) (DeviceMatch, bool)
}

// Config configures the native UDP/TCP syslog receiver.
type Config struct {
	UDPAddr           string
	TCPAddr           string
	RecvBufferBytes   int
	Workers           int
	QueueCapacity     int
	MaxFrameBytes     int
	MaxTCPConnections int
	TCPIdleTimeout    time.Duration
	MaxTrackedIPs     int
	DeviceLookup      DeviceLookup
	PolicyProvider    PolicyProvider
	Sink              victorialogs.Sink
	Registry          *observability.Registry
}

// WithDefaults fills unset numeric and collaborator defaults while preserving explicit empty listen addresses.
func (c Config) WithDefaults() Config {
	c.UDPAddr = strings.TrimSpace(c.UDPAddr)
	c.TCPAddr = strings.TrimSpace(c.TCPAddr)
	if c.RecvBufferBytes <= 0 {
		c.RecvBufferBytes = DefaultRecvBufferBytes
	}
	if c.Workers <= 0 {
		c.Workers = DefaultWorkers
	}
	if c.QueueCapacity <= 0 {
		c.QueueCapacity = DefaultQueueCapacity
	}
	if c.MaxFrameBytes <= 0 {
		c.MaxFrameBytes = MaxFrameBytes
	}
	if c.MaxTCPConnections <= 0 {
		c.MaxTCPConnections = MaxTCPConnections
	}
	if c.TCPIdleTimeout <= 0 {
		c.TCPIdleTimeout = TCPIdleTimeout
	}
	if c.MaxTrackedIPs <= 0 {
		c.MaxTrackedIPs = MaxTrackedIPs
	}
	if c.Registry == nil {
		c.Registry = observability.Default()
	}
	if c.PolicyProvider == nil {
		c.PolicyProvider = func() PolicySnapshot {
			return PolicySnapshot{UnknownIPPolicy: UnknownIPPolicyDrop}
		}
	}
	return c
}

type rawPacket struct {
	data       []byte
	sourceIP   netip.Addr
	receivedAt time.Time
	proto      string
}

// Receiver listens for UDP and TCP syslog messages, enforces per-IP rate limits and unknown-IP policy,
// parses structured RouterOS/RFC3164/RFC5424 frames, and forwards enriched entries to a VictoriaLogs Sink.
type Receiver struct {
	cfg     Config
	limiter *IPLimiter
	rawCh   chan rawPacket
	connSem chan struct{}

	mu          sync.Mutex
	started     bool
	closing     bool
	udpConn     net.PacketConn
	tcpListener net.Listener
	activeConns map[net.Conn]struct{}

	netWG    sync.WaitGroup
	workerWG sync.WaitGroup
	stopOnce sync.Once
}

// NewReceiver validates cfg and constructs a stopped Receiver ready for Start.
func NewReceiver(cfg Config) (*Receiver, error) {
	cfg = cfg.WithDefaults()
	if cfg.UDPAddr == "" && cfg.TCPAddr == "" {
		return nil, errors.New("syslog receiver requires at least one of UDPAddr or TCPAddr")
	}
	if cfg.Sink == nil {
		return nil, errors.New("syslog receiver requires a non-nil Sink")
	}
	return &Receiver{
		cfg:         cfg,
		limiter:     NewIPLimiter(cfg.MaxTrackedIPs),
		rawCh:       make(chan rawPacket, cfg.QueueCapacity),
		connSem:     make(chan struct{}, cfg.MaxTCPConnections),
		activeConns: make(map[net.Conn]struct{}),
	}, nil
}

// Start synchronously binds configured UDP and TCP listeners and starts the reader and parser worker pools.
func (r *Receiver) Start() error {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return errors.New("syslog receiver already started")
	}
	if r.closing {
		r.mu.Unlock()
		return errors.New("syslog receiver already stopped")
	}

	var (
		udpConn     net.PacketConn
		tcpListener net.Listener
		err         error
	)

	if r.cfg.UDPAddr != "" {
		udpConn, err = net.ListenPacket("udp", r.cfg.UDPAddr)
		if err != nil {
			r.mu.Unlock()
			return err
		}
		if uc, ok := udpConn.(*net.UDPConn); ok {
			if bufErr := uc.SetReadBuffer(r.cfg.RecvBufferBytes); bufErr != nil {
				slog.Warn("syslog: failed to set UDP read buffer; continuing with OS default",
					"addr", r.cfg.UDPAddr,
					"requested_bytes", r.cfg.RecvBufferBytes,
					"error", bufErr,
				)
			}
		}
	}

	if r.cfg.TCPAddr != "" {
		tcpListener, err = net.Listen("tcp", r.cfg.TCPAddr)
		if err != nil {
			if udpConn != nil {
				_ = udpConn.Close()
			}
			r.mu.Unlock()
			return err
		}
	}

	r.udpConn = udpConn
	r.tcpListener = tcpListener
	r.started = true
	r.mu.Unlock()

	for i := 0; i < r.cfg.Workers; i++ {
		r.workerWG.Add(1)
		go r.runWorker()
	}

	if udpConn != nil {
		r.netWG.Add(1)
		go r.runUDPReader(udpConn)
	}
	if tcpListener != nil {
		r.netWG.Add(1)
		go r.runTCPAccept(tcpListener)
	}
	return nil
}

// UDPAddr returns the bound UDP listener address, or nil when UDP is disabled or not started.
func (r *Receiver) UDPAddr() net.Addr {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.udpConn == nil {
		return nil
	}
	return r.udpConn.LocalAddr()
}

// TCPAddr returns the bound TCP listener address, or nil when TCP is disabled or not started.
func (r *Receiver) TCPAddr() net.Addr {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tcpListener == nil {
		return nil
	}
	return r.tcpListener.Addr()
}

// Stop closes all listeners and active TCP connections, waits for network readers to exit,
// closes the internal raw packet queue, and drains all parser workers into the Sink.
func (r *Receiver) Stop() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.closing = true
		started := r.started
		udpConn := r.udpConn
		tcpListener := r.tcpListener
		conns := make([]net.Conn, 0, len(r.activeConns))
		for c := range r.activeConns {
			conns = append(conns, c)
		}
		r.mu.Unlock()

		if udpConn != nil {
			_ = udpConn.Close()
		}
		if tcpListener != nil {
			_ = tcpListener.Close()
		}
		for _, c := range conns {
			_ = c.Close()
		}

		if !started {
			return
		}
		r.netWG.Wait()
		close(r.rawCh)
		r.workerWG.Wait()
	})
}

func (r *Receiver) runUDPReader(conn net.PacketConn) {
	defer r.netWG.Done()
	buf := make([]byte, r.cfg.MaxFrameBytes)

	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			if r.isClosing() || errors.Is(err, net.ErrClosed) {
				return
			}
			slog.Warn("syslog: UDP read error", "error", err)
			continue
		}
		if n <= 0 {
			continue
		}
		r.cfg.Registry.IncSyslogPacketsReceived(protoUDP)
		payload := append([]byte(nil), buf[:n]...)
		r.enqueueRaw(rawPacket{
			data:       payload,
			sourceIP:   extractNetIP(addr),
			receivedAt: time.Now().UTC(),
			proto:      protoUDP,
		})
	}
}

func (r *Receiver) runTCPAccept(ln net.Listener) {
	defer r.netWG.Done()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if r.isClosing() || errors.Is(err, net.ErrClosed) {
				return
			}
			slog.Warn("syslog: TCP accept error", "error", err)
			continue
		}

		select {
		case r.connSem <- struct{}{}:
		default:
			r.cfg.Registry.IncSyslogMessagesDropped(dropReasonConnectionLimit)
			_ = conn.Close()
			continue
		}

		if !r.trackConn(conn) {
			<-r.connSem
			_ = conn.Close()
			return
		}

		r.netWG.Add(1)
		go r.handleTCPConn(conn)
	}
}

func (r *Receiver) handleTCPConn(conn net.Conn) {
	defer func() {
		r.untrackConn(conn)
		_ = conn.Close()
		<-r.connSem
		r.netWG.Done()
	}()

	sourceIP := extractNetIP(conn.RemoteAddr())
	br := bufio.NewReaderSize(conn, 8192)
	maxBytes := r.cfg.MaxFrameBytes

	for {
		_ = conn.SetReadDeadline(time.Now().Add(r.cfg.TCPIdleTimeout))

		first, err := br.Peek(1)
		if err != nil {
			return
		}

		if first[0] >= '1' && first[0] <= '9' {
			frame, ok, fatal := r.readOctetOrLineFrame(br, maxBytes)
			if ok && len(frame) > 0 {
				r.cfg.Registry.IncSyslogPacketsReceived(protoTCP)
				r.enqueueRaw(rawPacket{
					data:       frame,
					sourceIP:   sourceIP,
					receivedAt: time.Now().UTC(),
					proto:      protoTCP,
				})
			}
			if fatal {
				return
			}
			continue
		}

		line, eof, oversized, readErr := readBoundedLine(br, nil, maxBytes)
		if oversized {
			r.cfg.Registry.IncSyslogMessagesDropped(dropReasonFrameTooLarge)
		} else if len(line) > 0 {
			r.cfg.Registry.IncSyslogPacketsReceived(protoTCP)
			r.enqueueRaw(rawPacket{
				data:       line,
				sourceIP:   sourceIP,
				receivedAt: time.Now().UTC(),
				proto:      protoTCP,
			})
		}
		if eof || readErr != nil {
			return
		}
	}
}

// readOctetOrLineFrame distinguishes RFC 6587 octet-counting ("<len> <frame>") from
// LF-delimited frames that start with digits (such as ISO-8601 "2026-01-01...").
func (r *Receiver) readOctetOrLineFrame(br *bufio.Reader, maxBytes int) (frame []byte, emit bool, fatal bool) {
	var prefix [12]byte
	n := 0

	for n < 10 {
		ch, err := br.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && n > 0 {
				return trimCRLF(prefix[:n]), true, true
			}
			return nil, false, true
		}
		if ch >= '0' && ch <= '9' {
			prefix[n] = ch
			n++
			continue
		}
		if ch == ' ' {
			frameLen, parseErr := strconv.Atoi(string(prefix[:n]))
			if parseErr != nil || frameLen <= 0 || frameLen > maxBytes {
				r.cfg.Registry.IncSyslogMessagesDropped(dropReasonFrameTooLarge)
				return nil, false, true
			}
			payload := make([]byte, frameLen)
			if _, readErr := io.ReadFull(br, payload); readErr != nil {
				return nil, false, true
			}
			return payload, true, false
		}
		if ch == '\n' {
			return trimCRLF(prefix[:n]), true, false
		}
		// Non-digit, non-space (e.g. '-' in "2026-01-01"): finish as LF-delimited line.
		prefix[n] = ch
		n++
		line, eof, oversized, readErr := readBoundedLine(br, prefix[:n], maxBytes)
		if oversized {
			r.cfg.Registry.IncSyslogMessagesDropped(dropReasonFrameTooLarge)
			return nil, false, eof || readErr != nil
		}
		return line, len(line) > 0, eof || readErr != nil
	}

	// More than 10 leading digits: read as bounded LF line.
	line, eof, oversized, readErr := readBoundedLine(br, prefix[:n], maxBytes)
	if oversized {
		r.cfg.Registry.IncSyslogMessagesDropped(dropReasonFrameTooLarge)
		return nil, false, eof || readErr != nil
	}
	return line, len(line) > 0, eof || readErr != nil
}

func readBoundedLine(br *bufio.Reader, prefix []byte, maxBytes int) (line []byte, eof bool, oversized bool, err error) {
	if len(prefix) > 0 {
		line = append(make([]byte, 0, len(prefix)+64), prefix...)
	}

	for {
		chunk, sliceErr := br.ReadSlice('\n')
		if !oversized {
			if len(line)+len(chunk) > maxBytes {
				oversized = true
				line = nil
			} else if len(chunk) > 0 {
				line = append(line, chunk...)
			}
		}

		if sliceErr == nil {
			break
		}
		if errors.Is(sliceErr, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(sliceErr, io.EOF) {
			eof = true
			break
		}
		return nil, false, oversized, sliceErr
	}

	if oversized {
		return nil, eof, true, nil
	}
	return trimCRLF(line), eof, false, nil
}

func trimCRLF(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func (r *Receiver) enqueueRaw(pkt rawPacket) {
	select {
	case r.rawCh <- pkt:
	default:
		r.cfg.Registry.IncSyslogMessagesDropped(dropReasonQueueFull)
	}
}

func (r *Receiver) runWorker() {
	defer r.workerWG.Done()

	for pkt := range r.rawCh {
		r.processPacket(pkt)
	}
}

func (r *Receiver) processPacket(pkt rawPacket) {
	policy := r.cfg.PolicyProvider()

	sourceIPStr := ""
	if pkt.sourceIP.IsValid() {
		sourceIPStr = pkt.sourceIP.Unmap().String()
	}

	var (
		match   DeviceMatch
		matched bool
	)
	if r.cfg.DeviceLookup != nil && sourceIPStr != "" {
		match, matched = r.cfg.DeviceLookup.LookupDeviceByIP(sourceIPStr)
	}

	if !matched && !policy.Allowed(pkt.sourceIP) {
		r.cfg.Registry.IncSyslogMessagesDropped(dropReasonUnknownIP)
		return
	}

	if !r.limiter.Allow(pkt.sourceIP, pkt.receivedAt, policy.RateLimitPerIP, policy.RateBurstPerIP) {
		r.cfg.Registry.IncSyslogMessagesDropped(dropReasonRateLimited)
		return
	}

	parsed, err := Parse(pkt.data, pkt.receivedAt, sourceIPStr)
	if err != nil {
		r.cfg.Registry.IncSyslogMessagesDropped(dropReasonParseError)
		return
	}
	r.cfg.Registry.IncSyslogMessagesParsed(parsed.Format)

	vendor := "unknown"
	deviceID := ""
	hostname := parsed.Hostname
	if matched {
		deviceID = match.DeviceID
		if match.Vendor != "" {
			vendor = match.Vendor
		}
		if match.Hostname != "" {
			hostname = match.Hostname
		}
	}
	if hostname == "" {
		hostname = sourceIPStr
	}

	r.cfg.Sink.Enqueue([]victorialogs.LogEntry{{
		Timestamp:  parsed.Timestamp,
		Message:    parsed.Message,
		SourceType: victorialogs.SourceTypeSyslog,
		Vendor:     vendor,
		DeviceID:   deviceID,
		Hostname:   hostname,
		SourceIP:   sourceIPStr,
		Severity:   parsed.Severity,
		Facility:   parsed.Facility,
		Topic:      parsed.Topic,
		Topics:     strings.Join(parsed.Topics, ","),
		AppName:    parsed.AppName,
		Protocol:   pkt.proto,
		Format:     parsed.Format,
	}})
}

func (r *Receiver) trackConn(c net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return false
	}
	r.activeConns[c] = struct{}{}
	return true
}

func (r *Receiver) untrackConn(c net.Conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.activeConns, c)
}

func (r *Receiver) isClosing() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closing
}

func extractNetIP(addr net.Addr) netip.Addr {
	switch a := addr.(type) {
	case *net.UDPAddr:
		return a.AddrPort().Addr().Unmap()
	case *net.TCPAddr:
		return a.AddrPort().Addr().Unmap()
	default:
		if addr == nil {
			return netip.Addr{}
		}
		host, _, err := net.SplitHostPort(addr.String())
		if err != nil {
			host = addr.String()
		}
		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			return ip.Unmap()
		}
		return netip.Addr{}
	}
}
