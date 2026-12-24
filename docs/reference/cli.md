---
title: Command line
description: The commands, flags and exit codes of the a2p binary.
audience: users
---

# Command line

| Command | Does |
|---|---|
| `a2p version`, `--version`, `-v` | Prints `a2p <version>` |
| `a2p help`, `--help`, `-h` | Prints the usage |

The version is the one set at link time, else the module version of a
`go install`ed binary, else `dev`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success |
| 2 | Usage error: no argument, more than one, or an unknown command. The usage goes to stderr |
