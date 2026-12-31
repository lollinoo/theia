#!/usr/bin/env python3
"""Deterministic RouterOS syslog simulator for the Theia WISP lab.

Emits realistic RouterOS RFC 3164 and ISO-8601 syslog frames derived from
topology.json across all 8 core RouterOS topics (system, interface, ospf,
bgp, firewall, account, health, pppoe) using only Python 3 stdlib.
"""

from __future__ import annotations

import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import random
import signal
import socket
import sys
import time


DEFAULT_TOPOLOGY_PATH = Path("/opt/wisp-lab/topology.json")
FALLBACK_TOPOLOGY_PATH = Path(__file__).resolve().with_name("topology.json")
DEFAULT_SYSLOG_PORT = 5514
FACILITY_LOCAL0 = 16
WARN_THROTTLE_SECONDS = 30.0
UDP_RESOLVE_TTL_SECONDS = 30.0

RFC3164_MONTHS = (
    "Jan", "Feb", "Mar", "Apr", "May", "Jun",
    "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
)

SEVERITY_CODE = {
    "critical": 2,
    "error": 3,
    "warning": 4,
    "info": 6,
    "debug": 7,
}

TOPIC_ORDER = (
    "system",
    "interface",
    "ospf",
    "bgp",
    "firewall",
    "account",
    "health",
    "pppoe",
)

_stop_requested = False


def _handle_signal(_signum: int, _frame: object) -> None:
    global _stop_requested
    _stop_requested = True


def _strip_cidr(value: str, fallback: str) -> str:
    if not value:
        return fallback
    return value.split("/", 1)[0].strip() or fallback


def _parse_fixed_time(raw: str) -> datetime.datetime:
    normalized = raw.strip()
    if normalized.endswith("Z"):
        normalized = normalized[:-1] + "+00:00"
    dt = datetime.datetime.fromisoformat(normalized)
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=datetime.timezone.utc)
    return dt.astimezone(datetime.timezone.utc)


def _format_rfc3164_ts(dt: datetime.datetime) -> str:
    utc = dt.astimezone(datetime.timezone.utc)
    month = RFC3164_MONTHS[utc.month - 1]
    return f"{month} {utc.day:2d} {utc.strftime('%H:%M:%S')}"


def _format_iso8601_ts(dt: datetime.datetime) -> str:
    utc = dt.astimezone(datetime.timezone.utc)
    return utc.strftime("%Y-%m-%dT%H:%M:%S+0000")


def _resolve_topology_path(explicit: str | None) -> Path:
    if explicit:
        return Path(explicit)
    env_path = os.environ.get("TOPOLOGY_PATH", "").strip()
    if env_path:
        return Path(env_path)
    if DEFAULT_TOPOLOGY_PATH.exists():
        return DEFAULT_TOPOLOGY_PATH
    return FALLBACK_TOPOLOGY_PATH


def _load_router_context(topology_path: Path, router_name: str) -> dict:
    topology = json.loads(topology_path.read_text(encoding="utf-8"))
    routers = topology.get("routers", {})
    access_devices = topology.get("access_devices", {})
    all_devices = {**routers, **access_devices}
    if router_name not in all_devices:
        raise SystemExit(f"router {router_name!r} not found in {topology_path}")

    router = all_devices[router_name]
    hostname = router.get("sys_name") or router_name
    model = router.get("model") or "CCR2004-16G-2S+"
    loopback_info = router.get("loopback") or {}
    loopback_ip = _strip_cidr(loopback_info.get("cidr", ""), f"10.255.0.{router.get('id', 1)}")
    default_area = loopback_info.get("area") or "0.0.0.0"

    interfaces = []
    for iface in router.get("interfaces") or []:
        peer_name = iface.get("peer", "")
        peer_if = iface.get("peer_if", "")
        peer_ip = ""
        if peer_name and peer_name in all_devices:
            for p_if in all_devices[peer_name].get("interfaces") or []:
                if p_if.get("name") == peer_if and p_if.get("cidr"):
                    peer_ip = _strip_cidr(p_if["cidr"], "")
                    break
        interfaces.append({
            "name": iface.get("name") or "ether1",
            "speed_mbps": int(iface.get("speed_mbps") or 1000),
            "ip": _strip_cidr(iface.get("cidr", ""), loopback_ip),
            "area": iface.get("area") or default_area,
            "peer": peer_name or "wisp-core-01",
            "peer_if": peer_if or "ether1",
            "peer_ip": peer_ip or "10.100.0.1",
        })

    if not interfaces:
        interfaces.append({
            "name": "ether1",
            "speed_mbps": 1000,
            "ip": loopback_ip,
            "area": default_area,
            "peer": "wisp-core-01",
            "peer_if": "ether1",
            "peer_ip": "10.100.0.1",
        })

    bgp_neighbors = []
    for neighbor in (router.get("bgp") or {}).get("neighbors") or []:
        bgp_neighbors.append({
            "address": neighbor.get("address") or "203.0.113.11",
            "remote_as": int(neighbor.get("remote_as") or 64512),
            "description": neighbor.get("description") or "upstream",
        })
    if not bgp_neighbors:
        bgp_neighbors.append({
            "address": "10.255.0.5",
            "remote_as": 65010,
            "description": "wisp-ix-edge-01",
        })

    return {
        "hostname": hostname,
        "model": model,
        "loopback_ip": loopback_ip,
        "interfaces": interfaces,
        "bgp_neighbors": bgp_neighbors,
    }


def _build_frame(
    ctx: dict,
    topic: str,
    rng: random.Random,
    ts: datetime.datetime,
    seq: int,
) -> str:
    hostname = ctx["hostname"]
    interfaces = ctx["interfaces"]
    # Cycle index breaks even-period parity locks across the 8-item TOPIC_ORDER.
    cycle = seq // len(TOPIC_ORDER)
    iface = interfaces[(seq + cycle) % len(interfaces)]
    out_iface = interfaces[(seq + cycle + 1) % len(interfaces)]
    neighbor = ctx["bgp_neighbors"][(seq + cycle) % len(ctx["bgp_neighbors"])]

    if topic == "system":
        severity = "info"
        topics_prefix = "system,info"
        variants = (
            f"configuration changed by admin on {ctx['model']}",
            f"clock synchronized via ntp (loopback {ctx['loopback_ip']})",
            f"scheduler job health-check completed on {hostname}",
        )
        msg = variants[rng.randrange(len(variants))]
    elif topic == "interface":
        if cycle % 2 == 0:
            severity = "warning"
            topics_prefix = "interface,warning"
            msg = f"{iface['name']} link down (peer {iface['peer']}:{iface['peer_if']})"
        else:
            severity = "info"
            topics_prefix = "interface,info"
            msg = (
                f"{iface['name']} link up (speed {iface['speed_mbps']}Mbps, "
                f"peer {iface['peer']}:{iface['peer_if']})"
            )
    elif topic == "ospf":
        severity = "info"
        topics_prefix = "ospf,route,info"
        msg = (
            f"neighbor {iface['peer_ip']} ({iface['peer']}) state Full "
            f"on {iface['name']} area {iface['area']}"
        )
    elif topic == "bgp":
        if rng.randrange(5) == 0:
            severity = "error"
            topics_prefix = "bgp,error"
            msg = (
                f"peer {neighbor['address']} (AS{neighbor['remote_as']} "
                f"{neighbor['description']}) HoldTimerExpired"
            )
        else:
            severity = "info"
            topics_prefix = "bgp,info"
            msg = (
                f"peer {neighbor['address']} (AS{neighbor['remote_as']} "
                f"{neighbor['description']}) Established"
            )
    elif topic == "firewall":
        severity = "info"
        topics_prefix = "firewall,info"
        src_port = rng.randint(40000, 60000)
        dst_port = (443, 53, 8443, 123)[rng.randrange(4)]
        msg = (
            f"forward: in:{iface['name']} out:{out_iface['name']}, proto TCP, "
            f"{iface['ip']}:{src_port}->{iface['peer_ip']}:{dst_port}"
        )
    elif topic == "account":
        severity = "info"
        topics_prefix = "account,info"
        action = ("logged in from 172.31.250.1 via ssh", "logged out from 172.31.250.1 via ssh")[
            rng.randrange(2)
        ]
        msg = f"user admin {action}"
    elif topic == "health":
        severity = "warning"
        topics_prefix = "health,warning"
        temp_c = rng.randint(58, 72)
        voltage = round(rng.uniform(23.6, 24.4), 1)
        msg = f"cpu-temperature high: {temp_c}C voltage: {voltage:.1f}V"
    elif topic == "pppoe":
        severity = "info"
        topics_prefix = "pppoe,ppp,info"
        sub_id = rng.randint(1, 250)
        state = ("connected", "authenticated")[rng.randrange(2)]
        msg = f"<pppoe-sub-{sub_id:04d}>: {state} on {iface['name']}"
    else:
        raise ValueError(f"unsupported topic: {topic}")

    pri = (FACILITY_LOCAL0 << 3) | SEVERITY_CODE[severity]
    # Alternate RFC 3164 and RouterOS ISO-8601 frames across both topics and cycles.
    if (seq + cycle) % 2 == 0:
        ts_str = _format_rfc3164_ts(ts)
    else:
        ts_str = _format_iso8601_ts(ts)
    return f"<{pri}>{ts_str} {hostname} {topics_prefix} {msg}"


def _parse_port(port_str: str, target: str) -> int:
    try:
        port = int(port_str)
    except ValueError as err:
        raise SystemExit(f"invalid port in target {target!r}: {port_str!r}") from err
    if not (1 <= port <= 65535):
        raise SystemExit(f"invalid port in target {target!r}: must be 1..65535")
    return port


def _parse_target(raw: str) -> tuple[str, int]:
    target = raw.strip()
    if not target:
        raise SystemExit("--target or SYSLOG_TARGET is required unless --stdout is set")
    if target.startswith("["):
        end = target.find("]")
        if end == -1:
            raise SystemExit(f"invalid IPv6 target: {target!r}")
        host = target[1:end].strip()
        if not host:
            raise SystemExit(f"invalid IPv6 target: {target!r}")
        rest = target[end + 1 :]
        if rest.startswith(":"):
            port = _parse_port(rest[1:], target)
        elif rest == "":
            port = DEFAULT_SYSLOG_PORT
        else:
            raise SystemExit(f"invalid IPv6 target: {target!r}")
        return host, port
    if target.count(":") > 1:
        raise SystemExit(
            f"invalid IPv6 target {target!r}: wrap IPv6 addresses in brackets, e.g. [::1]:5514"
        )
    if ":" in target:
        host, port_str = target.rsplit(":", 1)
        host = host.strip()
        if not host:
            raise SystemExit(f"invalid target {target!r}: missing host")
        return host, _parse_port(port_str, target)
    return target, DEFAULT_SYSLOG_PORT


class _SyslogSender:
    """Lazy-resolving UDP/TCP syslog sender with throttled stderr warnings."""

    def __init__(self, host: str, port: int, proto: str) -> None:
        self._host = host
        self._port = port
        self._proto = proto
        self._sock: socket.socket | None = None
        self._udp_dest: tuple | None = None
        self._udp_resolved_at = 0.0
        self._last_warn = 0.0

    def _warn(self, err: OSError) -> None:
        now = time.monotonic()
        if self._last_warn == 0.0 or (now - self._last_warn) >= WARN_THROTTLE_SECONDS:
            self._last_warn = now
            print(
                f"syslog-sim: unable to send to {self._host}:{self._port}/{self._proto}: {err}",
                file=sys.stderr,
                flush=True,
            )

    def _reset(self) -> None:
        if self._sock is not None:
            try:
                self._sock.close()
            except OSError:
                pass
            self._sock = None
        self._udp_dest = None
        self._udp_resolved_at = 0.0

    def send(self, frame: str) -> bool:
        socktype = socket.SOCK_DGRAM if self._proto == "udp" else socket.SOCK_STREAM
        try:
            # Periodically re-resolve UDP destinations so recreated containers with new IPs recover.
            if (
                self._proto == "udp"
                and self._sock is not None
                and (time.monotonic() - self._udp_resolved_at) >= UDP_RESOLVE_TTL_SECONDS
            ):
                self._reset()

            if self._sock is None:
                infos = socket.getaddrinfo(self._host, self._port, 0, socktype)
                family, stype, proto, _, sockaddr = infos[0]
                sock = socket.socket(family, stype, proto)
                self._sock = sock
                sock.settimeout(3.0)
                if self._proto == "tcp":
                    sock.connect(sockaddr)
                else:
                    self._udp_dest = sockaddr
                    self._udp_resolved_at = time.monotonic()

            if self._proto == "tcp":
                self._sock.sendall((frame + "\n").encode("utf-8"))
            else:
                assert self._udp_dest is not None
                self._sock.sendto(frame.encode("utf-8"), self._udp_dest)
            return True
        except (socket.gaierror, OSError) as err:
            self._reset()
            self._warn(err)
            return False

    def close(self) -> None:
        self._reset()


def _sleep_interruptible(seconds: float) -> None:
    deadline = time.monotonic() + seconds
    while not _stop_requested:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return
        time.sleep(min(remaining, 0.25))


def _parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Deterministic RouterOS syslog simulator for the Theia WISP lab."
    )
    parser.add_argument(
        "--router",
        default=os.environ.get("ROUTER_NAME", "").strip(),
        help="Router name from topology.json (default: env ROUTER_NAME)",
    )
    parser.add_argument(
        "--topology",
        default=None,
        help="Path to topology.json (default: /opt/wisp-lab/topology.json or sibling topology.json)",
    )
    parser.add_argument(
        "--target",
        default=os.environ.get("SYSLOG_TARGET", "").strip(),
        help="Syslog target host[:port] (default: env SYSLOG_TARGET, port 5514)",
    )
    parser.add_argument(
        "--proto",
        choices=("udp", "tcp"),
        default=os.environ.get("SYSLOG_PROTO", "udp").strip().lower() or "udp",
        help="Transport protocol: udp or tcp (default: env SYSLOG_PROTO or udp)",
    )
    parser.add_argument(
        "--interval",
        type=float,
        default=None,
        help="Seconds between messages in continuous/count mode (>= 0.1, default: env SYSLOG_INTERVAL_SECONDS or 5)",
    )
    parser.add_argument(
        "--seed",
        default=None,
        help="Deterministic PRNG seed string (default: router name)",
    )
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument(
        "--once",
        action="store_true",
        help="Emit one deterministic batch covering all 8 RouterOS topics and exit 0",
    )
    mode.add_argument(
        "--count",
        type=int,
        default=None,
        help="Emit N total messages and exit 0",
    )
    parser.add_argument(
        "--stdout",
        action="store_true",
        help="Write frames to stdout instead of sending over the network",
    )
    parser.add_argument(
        "--fixed-time",
        default=None,
        help="Fixed ISO-8601 UTC start timestamp for deterministic output",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    signal.signal(signal.SIGTERM, _handle_signal)
    signal.signal(signal.SIGINT, _handle_signal)

    args = _parse_args(sys.argv[1:] if argv is None else argv)
    if not args.router:
        raise SystemExit("--router or ROUTER_NAME is required")
    if args.count is not None and args.count < 0:
        raise SystemExit("--count must be >= 0")

    if args.interval is not None:
        raw_interval = args.interval
    else:
        env_interval = os.environ.get("SYSLOG_INTERVAL_SECONDS", "").strip()
        if not env_interval:
            raw_interval = 5.0
        else:
            try:
                raw_interval = float(env_interval)
            except ValueError as err:
                raise SystemExit(
                    f"invalid SYSLOG_INTERVAL_SECONDS {env_interval!r}: must be a number"
                ) from err
    if raw_interval != raw_interval or raw_interval in (float("inf"), float("-inf")):
        raise SystemExit(f"invalid interval {raw_interval!r}: must be finite")
    interval = max(0.1, raw_interval)
    topology_path = _resolve_topology_path(args.topology)
    ctx = _load_router_context(topology_path, args.router)

    seed_str = args.seed if args.seed is not None else args.router
    seed_int = int.from_bytes(hashlib.sha256(seed_str.encode("utf-8")).digest()[:8], "big")
    rng = random.Random(seed_int)

    fixed_base = _parse_fixed_time(args.fixed_time) if args.fixed_time else None

    sender: _SyslogSender | None = None
    if not args.stdout:
        host, port = _parse_target(args.target)
        sender = _SyslogSender(host, port, args.proto)

    def emit(seq: int, topic: str) -> None:
        if fixed_base is not None:
            ts = fixed_base + datetime.timedelta(seconds=seq)
        else:
            ts = datetime.datetime.now(datetime.timezone.utc)
        frame = _build_frame(ctx, topic, rng, ts, seq)
        if args.stdout:
            print(frame, flush=True)
        else:
            assert sender is not None
            sender.send(frame)

    try:
        if args.once:
            for seq, topic in enumerate(TOPIC_ORDER):
                if _stop_requested:
                    break
                emit(seq, topic)
            return 0

        if args.count is not None:
            for seq in range(args.count):
                if _stop_requested:
                    break
                emit(seq, TOPIC_ORDER[seq % len(TOPIC_ORDER)])
                if seq + 1 < args.count and not args.stdout:
                    _sleep_interruptible(interval)
            return 0

        seq = 0
        while not _stop_requested:
            emit(seq, TOPIC_ORDER[seq % len(TOPIC_ORDER)])
            seq += 1
            _sleep_interruptible(interval)
        return 0
    finally:
        if sender is not None:
            sender.close()


if __name__ == "__main__":
    raise SystemExit(main())
