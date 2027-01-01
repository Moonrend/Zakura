"""Run two offline desktops from a local full image. No host mounts or ports."""

import contextlib
import json
import subprocess
import sys
import time


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True, timeout=45).strip()


@contextlib.contextmanager
def desktop(image):
    cid = docker("run", "-d", "--pull=never", "--network=none", "--ipc=none",
                 "--cap-drop=ALL", "--security-opt=no-new-privileges:true",
                 "--pids-limit=512", "--memory=4g", "--cpus=2",
                 "-e", "ZAKURA_ENABLE_COMPUTER=1", image)
    try:
        docker("exec", cid, "sh", "-ec", """
            test "$(ls /sys/class/net)" = lo
            test ! -S /var/run/docker.sock
            grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status
            grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status
            timeout 30 sh -c 'until test -f /var/lib/zakura-features/.display-ready; do sleep .2; done'
            pgrep -x Xtigervnc
            test "$(stat -c %a /tmp/zakura-display/vnc.pass)" = 600
            test "$(stat -c %a /tmp/zakura-display/vnc.auth)" = 600
            test -w /var/cache/apt/archives/partial
            apt-config dump | grep -F 'APT::Sandbox::User "root";'
            command -v thunar xfce4-terminal mousepad
        """)
        docker("exec", cid, "python3", "-c", """
import socket
from pathlib import Path
listeners = [fields[1] for table in ('tcp', 'tcp6')
             if (path := Path('/proc/net', table)).exists()
             for line in path.read_text().splitlines()[1:]
             if (fields := line.split())[3] == '0A' and fields[1].endswith(':170C')]
assert listeners == ['0100007F:170C'], listeners
with socket.create_connection(('127.0.0.1', 5900), timeout=2) as client:
    stream = client.makefile('rb')
    assert stream.readline() == b'RFB 003.008\\n'
    client.sendall(b'RFB 003.008\\n')
    assert stream.read(2) == bytes([1, 2]), 'only VNC authentication may be offered'
""")
        docker("exec", "-d", cid, "mousepad")
        yield cid
    finally:
        docker("rm", "-f", cid)


def snapshot(cid):
    return json.loads(docker("exec", cid, "zakura-desktop-a11y", "snapshot"))


def editor(cid):
    deadline = time.monotonic() + 25
    while time.monotonic() < deadline:
        data = snapshot(cid)
        if {"xfdesktop", "xfce4-panel", "mousepad"} <= set(data["context"]["applications"]):
            for node in data["items"]:
                if node["editable"] and node["focused"] and node["role"] == "text":
                    return data["session"], node
        time.sleep(.25)
    raise RuntimeError("Desktop or focused Mousepad editor unavailable")


def test(image):
    with desktop(image) as first, desktop(image) as second:
        session, node = editor(first)
        other, _ = editor(second)
        assert session != other
        text = "独立工作区 ✓"
        request = json.dumps(dict(mode="type", targets=[node["handle"]], session=session, text=text))
        result = json.loads(docker("exec", first, "zakura-desktop-a11y", "resolve", request))
        assert result["method"] == "at-spi-editable-text" and editor(first)[1]["text"] == text
        rejected = subprocess.run(["docker", "exec", second, "zakura-desktop-a11y", "resolve", request],
                                  timeout=15, capture_output=True, text=True)
        assert rejected.returncode and "session changed" in rejected.stderr
        assert editor(second)[1]["text"] == ""
        print("AT-SPI Unicode input and cross-workspace rejection passed")


if __name__ == "__main__":
    test(sys.argv[1])
