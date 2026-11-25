#!/usr/bin/env node
"use strict";

// Runs the prebuilt nxgans binary for this platform, passing arguments,
// stdio and the exit status through unchanged.

const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");

const systems = { linux: "linux", darwin: "darwin", win32: "windows" };
const arches = { x64: "amd64", arm64: "arm64" };

const os = systems[process.platform];
const arch = arches[process.arch];
if (!os || !arch) {
  console.error(`nxgans: no prebuilt binary for ${process.platform}/${process.arch}`);
  process.exit(1);
}

const binary = path.join(
  __dirname,
  "..",
  "binaries",
  `${os}-${arch}`,
  os === "windows" ? "nxgans.exe" : "nxgans",
);

// npm only marks the launcher executable; the binary keeps the mode it was
// packed with, so restore it when an install dropped it.
if (os !== "windows") {
  try {
    fs.accessSync(binary, fs.constants.X_OK);
  } catch {
    try {
      fs.chmodSync(binary, 0o755);
    } catch {
      // spawnSync below reports the real error.
    }
  }
}

const result = spawnSync(binary, process.argv.slice(2), { stdio: "inherit" });
if (result.error) {
  console.error(`nxgans: cannot run ${binary}: ${result.error.message}`);
  process.exit(1);
}
if (result.signal) {
  process.kill(process.pid, result.signal);
}
process.exit(result.status ?? 1);
