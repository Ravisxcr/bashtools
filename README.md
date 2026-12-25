# bashtools

Common Unix command-line tools for Windows, written in Go. Each builds to a standalone `.exe`.

## Build

Requires Go 1.22+.

```bat
build.bat
```

Binaries are written to `bin\`. Add that folder to your `PATH` to use them.

To build a single tool:

```bat
go build -o bin\grep.exe .\cmd\grep
```

## Tools

| Category | Commands |
|---|---|
| Files | `basename` `chmod` `chown` `cp` `df` `dirname` `du` `file` `find` `ln` `ls` `mkdir` `mktemp` `mv` `pwd` `realpath` `rm` `rmdir` `stat` `touch` `tree` `truncate` |
| Text | `awk` `cat` `comm` `cut` `diff` `echo` `fold` `grep` `head` `join` `less` `nl` `paste` `rev` `sed` `sort` `split` `tac` `tail` `tee` `tr` `uniq` `wc` |
| Processes | `htop` `kill` `killall` `pgrep` `pkill` `ps` `top` |
| System | `date` `env` `free` `id` `nproc` `printenv` `uname` `uptime` `which` |
| Archives and hashes | `base64` `gzip` `md5sum` `sha256sum` `unzip` `zip` |
| Scripting | `false` `seq` `sleep` `true` `watch` `xargs` `yes` |

## Test

```bat
go test ./...
```

## Layout

- `cmd/`: one directory per tool
- `internal/`: shared packages
