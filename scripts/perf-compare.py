#!/usr/bin/env python3
"""按场景交替运行两个固定的 Go 基准程序。每次启动独立进程和测试库。"""

import argparse
import csv
import os
import re
import subprocess
from pathlib import Path

# 固定请求数，避免 Go 自动调节迭代次数造成数据库规模不同。
CASES = {
    "queue": [
        ("queue", "FakeBacklog", 5000),
        ("queue", "FakeBacklogEightChannels", 5000),
        ("queue", "QueueExpiryBurst", 5000),
        ("queue", "QueueLowLoad", 100),
        ("queue", "PostgresQueueLatency/1ms", 5000),
        ("queue", "PostgresQueueLatency/5ms", 5000),
    ],
    "scheduling": [
        ("app", "QueueStartup/Agent", 4096),
        ("app", "QueueStartup/Device", 4096),
        ("app", "QueueStartup/Skew", 4096),
        ("queue", "PostgresQueueControls/Analyzed", 5000),
        ("queue", "PostgresQueueControls/EightByFour", 5000),
        ("queue", "PostgresQueueControls/OneBy64", 5000),
        ("queue", "PostgresExpiryLatency/1ms", 5000),
        ("queue", "PostgresExpiryLatency/5ms", 5000),
        ("queue", "PostgresQueueTrickle/1ms", 100),
        ("queue", "PostgresQueueTrickle/5ms", 100),
    ],
    "http": [
        ("app", "HTTPIngest/" + name, count)
        for name, count in [
            ("Single", 150),
            ("Batch100", 60),
            ("Batch500", 40),
            ("Body8KiB", 20),
            ("Body60KiB", 20),
            ("Concurrent", 400),
            ("Direct", 40),
            ("Digest", 40),
            ("Idempotent", 40),
            ("IdempotentHistory", 40),
            ("EndToEnd", 50),
            ("EndToEndEight", 50),
            ("EndToEndSerial", 50),
            ("1ms", 30),
            ("5ms", 30),
        ]
    ],
    "sender": [("app", f"HTTPSender/Concurrency{n}", 50) for n in (8, 32, 64)],
    "component": [
        ("app", "RouteMatch/Source", 30000),
        ("app", "RouteMatch/ShortList", 30000),
        ("app", "RouteMatch/Contains", 30000),
        ("app", "RouteRender", 10000),
        ("app", "WebhookRender/Default", 30000),
        ("app", "WebhookRender/Custom", 30000),
        ("agent", "AgentReserve", 20000),
        ("agent", "AgentSender/Fake", 100000),
        ("agent", "AgentSender/Webhook", 20000),
        # 长连接单次投递在几十微秒量级，覆盖足够多次发送以减少建连后抖动。
        ("agent", "AgentDelivery", 20000),
        ("push", "PushReceipt", 80),
    ],
    "history": [("maintenance", "History", 20)],
    "deadletter": [
        ("storage", "DeadLetter/Replay", 10),
        ("storage", "DeadLetter/Cancel", 10),
        ("storage", "DeadLetter/Replay1ms", 1),
        ("storage", "DeadLetter/Cancel1ms", 1),
    ],
    "burst": [
        ("storage", "PostgresClaimAfterIdle", 32),
        ("storage", "QueueDiscovery/Scheduled", 30),
        ("storage", "QueueDiscovery/All", 20),
    ],
    "recovery": [
        ("storage", "QueueDiscovery/Dense", 10),
        ("storage", "QueueDiscovery/Sparse", 100),
        ("storage", "QueueDiscovery/Idle", 100),
        ("storage", "LeaseRecovery/Local", 1000),
        ("storage", "LeaseRecovery/1ms", 1000),
    ],
}

COLUMNS = """backend scene round version n ns/op B/op allocs/op msg/s
http-p50-us http-p95-us http-p99-us wal-B/req wal-file-B rounds/req rounds/tx
valid-p10-us valid-p95-us cycle-p95-us cycle-p99-us expiry-ms ping-us ack/s deliveries/s first-us
pool-idle-closed pool-waits pool-wait-ms
process-wall-s process-user-s process-sys-s process-rss-KiB""".split()


def measure(path, backend, scene, n, cpus, same_app_limits):
    env = os.environ.copy()
    if backend == "sqlite":
        for key in ("POSTGRES", "OWNER", "ADMIN"):
            env.pop("NOTIFYRELAY_TEST_" + key, None)
    if backend == "postgres" and not same_app_limits:
        env["GOMAXPROCS"] = "4"
        env.pop("GOMEMLIMIT", None)
    else:
        env.update(GOMAXPROCS="2", GOMEMLIMIT="192MiB")
    parts = ("Benchmark" + scene).split("/")
    pattern = "/".join("^" + re.escape(p) + "$" for p in parts)
    cmd = ["/usr/bin/time", "-f", "RESOURCE %e %U %S %M"]
    if cpus:
        cmd.extend(["taskset", "-c", cpus])
    cmd += [
        str(path.resolve()),
        "-test.run=^$",
        "-test.bench=" + pattern,
        f"-test.benchtime={n}x",
        "-test.benchmem",
        "-test.timeout=10m",
    ]
    proc = subprocess.run(
        cmd, env=env, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT
    )
    lines = proc.stdout.splitlines()
    rows = [line.split() for line in lines if line.startswith("Benchmark")]
    if proc.returncode or len(rows) != (2 if scene == "History" else 1):
        raise SystemExit(f"{path.name} {backend} {scene}\n{proc.stdout}")
    # History 的两个子项共享建库过程，进程资源只能计算一次。
    resources = next(line.split()[1:] for line in lines if line.startswith("RESOURCE "))
    for name, count, *fields in rows:
        if int(count) != n or len(fields) % 2:
            raise SystemExit(proc.stdout)
        values = dict(zip(fields[1::2], fields[::2]))
        values.update(zip(COLUMNS[-4:], resources))
        label = name.removeprefix("Benchmark").rsplit("-", 1)[0]
        yield dict(backend=backend, scene=label, n=count, **values)


def cases(args):
    match = re.compile(args.match)
    for group in args.groups:
        for pkg, scene, count in CASES[group]:
            if not match.search(scene):
                continue
            # 低负载逐条放行，迭代数独立于一次性预置的积压量。
            if args.backlog_size is not None and group == "queue" and scene != "QueueLowLoad":
                count = args.backlog_size
            for backend in args.backend:
                if backend == "sqlite" and (scene.startswith("Postgres") or scene.endswith("ms")):
                    continue
                if backend == "postgres" and (
                    pkg == "agent" or scene == "RouteRender" or scene.startswith(("RouteMatch/", "WebhookRender/"))
                ):
                    continue
                yield backend, pkg, scene, count


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path, help="包含 ref-包名.test 和 opt-包名.test 的目录")
    parser.add_argument("output", type=Path)
    parser.add_argument("--rounds", type=int, default=5)
    backends = ["sqlite", "postgres"]
    parser.add_argument("--backend", nargs="+", default=backends, choices=backends)
    parser.add_argument("--groups", nargs="+", default=list(CASES), choices=CASES)
    parser.add_argument("--match", default=".", help="场景名正则表达式")
    parser.add_argument("--backlog-size", type=int, help="队列积压场景的有效任务数（默认 5000）")
    parser.add_argument("--sqlite-cpus")
    parser.add_argument("--postgres-cpus")
    parser.add_argument(
        "--same-app-limits", action="store_true",
        help="两种应用进程统一使用 GOMAXPROCS=2 和 GOMEMLIMIT=192MiB，数据库进程需单独限制",
    )
    args = parser.parse_args()
    if args.backlog_size is not None and args.backlog_size < 1:
        parser.error("积压任务数必须为正整数")
    selected = list(cases(args))
    if not selected or args.rounds < 1:
        parser.error("请选择至少一个场景和一轮对照")
    needs_postgres = any(db == "postgres" for db, *_ in selected)
    if needs_postgres and not os.getenv("NOTIFYRELAY_TEST_POSTGRES"):
        parser.error("缺少 NOTIFYRELAY_TEST_POSTGRES，测量 SQLite 可指定 --backend sqlite")
    with args.output.open("x", encoding="utf-8", newline="") as output:
        fields = COLUMNS
        if "sender" in args.groups:
            fields = fields + [
                "concurrency", "send-ms", "min-send-ms",
                "claim-calls", "claim-ms-total", "send-calls", "send-ms-total",
                "complete-calls", "complete-ms-total", "combined-cycles", "refilled",
            ]
        table = csv.DictWriter(output, fieldnames=fields, lineterminator="\n")
        table.writeheader()
        for backend, pkg, scene, count in selected:
            cpus = args.sqlite_cpus if backend == "sqlite" else args.postgres_cpus
            for i in range(1, args.rounds + 1):
                order = ("ref", "opt") if i % 2 else ("opt", "ref")
                for version in order:
                    path = args.directory / f"{version}-{pkg}.test"
                    for row in measure(path, backend, scene, count, cpus, args.same_app_limits):
                        table.writerow(dict(round=i, version=version, **row))
                        output.flush()
                        print(backend, row["scene"], i, version, row["ns/op"], flush=True)


if __name__ == "__main__":
    main()
