#!/usr/bin/env python3
"""跨平台构建脚本：只产出 windows/amd64 与 linux/amd64 两个常用架构。

用法:
    python scripts/build.py                 # 输出到 build/
    python scripts/build.py --out dist
    python scripts/build.py --version 0.1.0
"""

from __future__ import annotations

import argparse
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
NAME = "fuck-isp-bulk-dl"
TARGETS = [
    ("windows", "amd64"),
    ("linux", "amd64"),
]


def read_version() -> str:
    src = (ROOT / "cmd" / "fuck-isp-bulk-dl" / "version.go").read_text(encoding="utf-8")
    m = re.search(r'var\s+version\s*=\s*"([^"]+)"', src)
    if not m:
        raise SystemExit("无法从 version.go 解析版本号")
    return m.group(1)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", default="build", help="输出目录 (默认 build)")
    parser.add_argument("--version", default=None, help="覆盖 version.go 中的版本号")
    args = parser.parse_args()

    version = args.version or read_version()
    out_dir = (ROOT / args.out).resolve()
    out_dir.mkdir(parents=True, exist_ok=True)

    go = shutil.which("go")
    if not go:
        print("未找到 go 可执行文件，请先安装并加入 PATH", file=sys.stderr)
        return 1

    env_base = os.environ.copy()
    env_base["CGO_ENABLED"] = "0"

    for goos, goarch in TARGETS:
        name = f"{NAME}-v{version}-{goos}-{goarch}"
        if goos == "windows":
            name += ".exe"
        out = out_dir / name
        env = env_base.copy()
        env["GOOS"] = goos
        env["GOARCH"] = goarch
        cmd = [
            go,
            "build",
            "-buildvcs=false",
            "-trimpath",
            "-ldflags",
            f"-s -w -X main.version={version}",
            "-o",
            str(out),
            "./cmd/fuck-isp-bulk-dl",
        ]
        print(f"[build] {goos}/{goarch} -> {out.name}")
        subprocess.run(cmd, cwd=ROOT, env=env, check=True)
    print(f"[build] 完成，版本 v{version}，输出目录 {out_dir}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
