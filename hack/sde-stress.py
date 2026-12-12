#!/usr/bin/env python3
"""Run a command many times, its standard output piped to tee as the
test-avx512-emulated recipe pipes it, and count the runs that do not end.

usage: sde-stress.py LABEL COUNT BOUND OUTDIR -- COMMAND...

A run is one of:
  ok        the command exited 0 and tee saw the end of its output
  fail      the command exited with another status
  hang      the command had not exited after BOUND seconds
  pipeheld  the command exited, and tee had not seen the end of its output
            ten seconds later: something the command started holds the pipe

For a hang, the state of every process of the command's session is written to
OUTDIR before anything is killed, then the Go test binary is sent SIGQUIT for
its goroutines, then the session is killed.
"""

import os
import signal
import statistics
import subprocess
import sys
import time

TEE_GRACE = 10
QUIT_GRACE = 5


def read(path):
    try:
        with open(path, "rb") as handle:
            return handle.read().decode("utf-8", "replace")
    except OSError as err:
        return f"<{err.strerror}>"


def session_of(leader):
    """The processes whose session is leader's, from /proc: (pid, comm)."""
    found = []
    try:
        entries = os.listdir("/proc")
    except OSError:
        return found
    for entry in entries:
        if not entry.isdigit():
            continue
        stat = read(f"/proc/{entry}/stat")
        close = stat.rfind(")")
        if close < 0:
            continue
        fields = stat[close + 2 :].split()
        # After the name: state, ppid, pgrp, session.
        if len(fields) > 3 and fields[3] == str(leader):
            found.append((int(entry), stat[stat.find("(") + 1 : close]))
    return sorted(found)


def kernel_stack(pid, tid):
    try:
        done = subprocess.run(
            ["sudo", "-n", "cat", f"/proc/{pid}/task/{tid}/stack"],
            capture_output=True,
            timeout=10,
            check=False,
        )
    except (OSError, subprocess.TimeoutExpired) as err:
        return f"<{err}>"
    return (done.stdout + done.stderr).decode("utf-8", "replace")


def describe(leader, out):
    """Write what the kernel says of each process of the session, and of
    each of its threads."""
    for pid, comm in session_of(leader):
        out.write(f"\n===== process {pid} ({comm})\n")
        out.write("cmdline: " + read(f"/proc/{pid}/cmdline").replace("\0", " ") + "\n")
        out.write(read(f"/proc/{pid}/status"))
        try:
            tids = sorted(int(tid) for tid in os.listdir(f"/proc/{pid}/task"))
        except OSError:
            tids = []
        for tid in tids:
            task = f"/proc/{pid}/task/{tid}"
            stat = read(f"{task}/stat")
            close = stat.rfind(")")
            state = stat[close + 2 : close + 3] if close >= 0 else "?"
            out.write(
                f"--- thread {tid} state {state} wchan {read(f'{task}/wchan')}"
                f" syscall {read(f'{task}/syscall').strip()}\n"
            )
            out.write(kernel_stack(pid, tid))


def kill_session(leader):
    for pid, _ in session_of(leader):
        try:
            os.kill(pid, signal.SIGKILL)
        except OSError:
            pass
    try:
        os.killpg(leader, signal.SIGKILL)
    except OSError:
        pass


def tail(path, lines):
    return "".join(read(path).splitlines(keepends=True)[-lines:])


def one(index, bound, outdir, command):
    stem = os.path.join(outdir, f"run-{index:04d}")
    with open(stem + ".err", "wb") as err:
        proc = subprocess.Popen(
            command, stdout=subprocess.PIPE, stderr=err, start_new_session=True
        )
    tee = subprocess.Popen(
        ["tee", stem + ".log"], stdin=proc.stdout, stdout=subprocess.DEVNULL
    )
    proc.stdout.close()
    started = time.monotonic()
    verdict = "ok"
    try:
        status = proc.wait(timeout=bound)
    except subprocess.TimeoutExpired:
        verdict = "hang"
        with open(stem + ".hang", "w", encoding="utf-8") as out:
            out.write(f"not exited after {bound}s\n")
            out.write("last lines of its output:\n" + tail(stem + ".log", 5))
            describe(proc.pid, out)
            sent = []
            for pid, comm in session_of(proc.pid):
                if comm.endswith(".test"):
                    try:
                        os.kill(pid, signal.SIGQUIT)
                        sent.append(pid)
                    except OSError:
                        pass
            out.write(f"\nSIGQUIT sent to {sent}\n")
            try:
                status = proc.wait(timeout=QUIT_GRACE)
                out.write(f"exited {status} after SIGQUIT\n")
            except subprocess.TimeoutExpired:
                out.write(f"still not exited {QUIT_GRACE}s after SIGQUIT\n")
                describe(proc.pid, out)
        kill_session(proc.pid)
        status = proc.wait()
    elapsed = time.monotonic() - started
    try:
        tee.wait(timeout=TEE_GRACE)
    except subprocess.TimeoutExpired:
        if verdict == "ok":
            verdict = "pipeheld"
            with open(stem + ".hang", "w", encoding="utf-8") as out:
                out.write(f"exited {status}; its output was still open {TEE_GRACE}s later\n")
                describe(proc.pid, out)
        kill_session(proc.pid)
        tee.kill()
        tee.wait()
    if verdict == "ok" and status != 0:
        verdict = "fail"
    if verdict == "ok":
        for suffix in (".log", ".err"):
            os.unlink(stem + suffix)
    return verdict, status, elapsed


def cpu():
    info = read("/proc/cpuinfo")
    model = "unknown"
    avx512f = "unknown"
    for line in info.splitlines():
        if line.startswith("model name") and model == "unknown":
            model = line.split(":", 1)[1].strip()
        if line.startswith("flags") and avx512f == "unknown":
            avx512f = "yes" if " avx512f" in line else "no"
    return model, avx512f


def main():
    args = sys.argv[1:]
    if len(args) < 6 or args[4] != "--":
        sys.exit(__doc__)
    label, count, bound, outdir = args[0], int(args[1]), int(args[2]), args[3]
    command = args[5:]
    os.makedirs(outdir, exist_ok=True)
    counts = {"ok": 0, "fail": 0, "hang": 0, "pipeheld": 0}
    times = []
    for index in range(1, count + 1):
        verdict, status, elapsed = one(index, bound, outdir, command)
        counts[verdict] += 1
        if verdict == "ok":
            times.append(elapsed)
            continue
        stem = os.path.join(outdir, f"run-{index:04d}")
        print(f"::group::run {index}: {verdict}, status {status}, after {elapsed:.1f}s", flush=True)
        for suffix in (".hang", ".err", ".log"):
            if os.path.exists(stem + suffix):
                print(f"----- {suffix[1:]}")
                print(read(stem + suffix), flush=True)
        print("::endgroup::", flush=True)
    model, avx512f = cpu()
    spread = "none"
    if times:
        spread = f"{min(times):.2f}/{statistics.median(times):.2f}/{max(times):.2f}"
    summary = (
        f"STRESS {label} runs={count} ok={counts['ok']} hang={counts['hang']}"
        f" pipeheld={counts['pipeheld']} fail={counts['fail']}"
        f" seconds(min/median/max)={spread} host_avx512f={avx512f} cpu=\"{model}\""
    )
    print(summary, flush=True)
    target = os.environ.get("GITHUB_STEP_SUMMARY")
    if target:
        with open(target, "a", encoding="utf-8") as out:
            out.write(summary + "\n")


if __name__ == "__main__":
    main()
