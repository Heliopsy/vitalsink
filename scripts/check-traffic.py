"""List every host that the containers contact, without root.

Watches the bridges of the containers inside Podman's own network namespace. Traffic of the
host itself, such as the copy of a backup or the download of an image, is not on them.
"""
import collections
import ipaddress
import json
import os
import pathlib
import re
import signal
import subprocess
import sys
import threading
import time

root = pathlib.Path(__file__).resolve().parent.parent
PACKET = re.compile(r"^IP6? (\S+) > (\S+): (.*)$")
QUESTION = re.compile(r"^(\d+)\S* (?:\[\S+\] )*[A-Za-z0-9]+\? (\S+)\. ")
ANSWER = re.compile(r"^(\d+)\S* .*?\d+/\d+/\d+ (.*)$")


def run(*command):
    return subprocess.run(command, check=True, capture_output=True, text=True).stdout


def split(end):
    """Split 10.0.0.1.53 or fd00::1.53 into address and port. Some protocols have no port."""
    if end.count(".") == (1 if ":" in end else 4):
        return end.rsplit(".", 1)
    return end, ""


def watch(ids, seconds):
    """Return the destinations outside the containers' networks and the names they looked up."""
    names, bridges = {}, {}
    for box in json.loads(run("podman", "inspect", *ids)):
        for network, state in box["NetworkSettings"]["Networks"].items():
            bridges[network] = None
            for address in (state.get("IPAddress"), state.get("GlobalIPv6Address")):
                if address:
                    names[address] = box["Name"]
    if not bridges:
        sys.exit("the containers have no network of their own, nothing can be recorded")
    for network in json.loads(run("podman", "network", "inspect", *bridges)):
        bridges[network["name"]] = (network["network_interface"], [s["subnet"] for s in network["subnets"]])

    contacts, asked, questions, known = collections.Counter(), set(), {}, {}
    problems, containers = [], set()

    def read(process, subnets):
        # Routers never pass on the last two, so they do not leave the bridge.
        inside = [ipaddress.ip_network(s) for s in [*subnets, "224.0.0.0/24", "ff02::/16"]]
        for line in process.stdout:
            if not (match := PACKET.match(line)):
                continue
            (source, source_port), (target, target_port), rest = split(match[1]), split(match[2]), match[3]
            if target_port == "53" and (question := QUESTION.match(rest)):
                questions[target, source, source_port, question[1]] = question[2]
                asked.add((names.get(source, source), question[2]))
            if source_port == "53" and (answer := ANSWER.match(rest)):
                name = questions.get((source, target, target_port, answer[1]))
                for address in re.findall(r"\bA{1,4} ([0-9a-f.:]+)", answer[2]):
                    known[address] = name or known.get(address)
                    if any(ipaddress.ip_address(address) in n for n in inside):
                        containers.add(name)
            if not any(ipaddress.ip_address(target) in n for n in inside):
                protocol = "udp" if rest.startswith("UDP") else "tcp" if rest.startswith("Flags") else "other"
                contacts[names.get(source, source), target, target_port or "-", protocol] += 1

    def guarded(process, subnets):
        try:
            read(process, subnets)
        except Exception as error:  # A thread that dies silently would look like no traffic.
            problems.append(repr(error))

    captures = []
    for interface, subnets in bridges.values():
        nets = lambda side: "(" + " or ".join(f"{side} net {s}" for s in subnets) + ")"
        captures.append(process := subprocess.Popen(
            ["podman", "unshare", "--rootless-netns", "tcpdump", "-i", interface, "-Z", "root", "-nn", "-t", "-l",
             f"port 53 or ({nets('src')} and not {nets('dst')})"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True))
        said = []
        # It says so once it records. Without that, silence would look like no traffic.
        for line in process.stderr:
            if line.startswith("listening on"):
                break
            said.append(line.strip())
        else:
            sys.exit("cannot record: " + " ".join(said))
        threading.Thread(target=process.stderr.read, daemon=True).start()
        process.reader = threading.Thread(target=guarded, args=(process, subnets))
        process.reader.start()
    yield
    try:
        time.sleep(seconds)
    except KeyboardInterrupt:
        print("stopped early")
    ended = any(p.poll() is not None for p in captures)
    for process in captures:
        if process.poll() is None:
            os.killpg(process.pid, signal.SIGINT)
        process.reader.join()
    if ended or problems:
        sys.exit("the recording failed, its result would not be complete: " + " ".join(problems))
    yield contacts, {(c, n) for c, n in asked if n not in containers}, known


def show(contacts, asked, known):
    if not contacts:
        print("no traffic to other hosts")
    for (container, address, port, protocol), packets in sorted(contacts.items()):
        print(f"{container}  ->  {known.get(address) or 'name not seen'}  {address}  {protocol} {port}  {packets} packets")
    for container, name in sorted(asked):
        print(f"{container}  looked up  {name}")


def self_test():
    """A container contacts an address reserved for documentation. The recording must show it."""
    name = f"vs-traffic-test-{os.getpid()}"
    image = re.search(r"image: (\S*/postgres:\S+)", (root / "compose.yaml").read_text())[1]
    try:
        run("podman", "network", "create", name)
        run("podman", "run", "-d", "--name", name, "--network", name, "--entrypoint", "sleep", image, "120")
        recording = watch([name], 6)
        next(recording)
        run("podman", "exec", "-d", name, "bash", "-c",
            "getent hosts vitalsink-self-test.invalid; exec 3<>/dev/tcp/192.0.2.1/443")
        contacts, asked, known = next(recording)
    finally:
        subprocess.run(["podman", "rm", "-f", "-v", "-t", "0", name], capture_output=True, check=False)
        subprocess.run(["podman", "network", "rm", name], capture_output=True, check=False)
    show(contacts, asked, known)
    if (name, "192.0.2.1", "443", "tcp") not in contacts:
        sys.exit("FAILED: the deliberate connection was not seen")
    if (name, "vitalsink-self-test.invalid") not in asked:
        sys.exit("FAILED: the deliberate lookup was not seen")
    print("ok: the deliberate connection and lookup were seen")


def main(args):
    if args == ["--self-test"]:
        return self_test()
    try:
        minutes = float(args[0]) if args else 10
        if len(args) > 1 or not 0 < minutes < 100000:
            raise ValueError
    except ValueError:
        sys.exit("usage: just check-traffic [<minutes>] | --self-test")
    ids = run(root / "scripts/compose.sh", "ps", "-q").split()
    if not ids:
        sys.exit("vitalsink is not running, start it with: just up")
    recording = watch(ids, minutes * 60)
    next(recording)
    print(f"recording for {minutes:g} minutes, Ctrl-C stops early", flush=True)
    show(*next(recording))


main(sys.argv[1:])
