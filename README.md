<a href="https://ximworks.com/ximium"><img src="docs/icon.png" width="64" alt="Ximium"></a>

# Ximium by XIM

**All your AI tools. One small window.**

[Website and live demo](https://ximworks.com/ximium) · [Download for Windows, Linux and Mac](#install)

Everything for AI work on your computer in one window: services such as n8n and
ComfyUI, coding agents, local models, packages, runtimes and programs. Ximium
finds what is installed, starts and stops it, updates and removes it, and
installs new tools with one click. For Windows, Linux and Mac.

![The list of models, dark](docs/models-dark.png)

## Manage it all in one place

I was having trouble finding all the AI tools and models on my PC. Some came
through npm, some through pip, and every app had its own folder for models.
Sometimes I couldn't even remember if I had already downloaded a model. So I
built Ximium to manage it all in one place.

It is free and open source, and the downloads are small: 5 MB for Windows, 6 MB
for Linux.

## What it does

- **Finds everything, fast.** It reads files, databases and the registry directly
  and never starts a package manager to build its list. The last list is there
  the moment the window opens, and changes show up by themselves.
- **Services.** Start, stop and open n8n, Ollama, ComfyUI, Open WebUI, Docker
  containers and others, with their ports, logs and memory.
- **Agents.** Claude Code, Codex, Gemini CLI, Cursor and others, and the MCP
  servers they use.
- **Models.** Ollama, LM Studio, Hugging Face and loose model files on every
  drive, with parameters, quantisation and size. It also shows models that lie
  on the disk more than once.
- **Packages.** npm, pnpm, bun, pip, uv, pipx, conda, cargo, go, dotnet and editor
  extensions. On Windows also scoop and choco, on Linux apt, dnf, pacman, zypper,
  Flatpak, Snap and AppImages, and on a Mac Homebrew.
- **Installs more than 50 tools with one click** from winget, npm, PyPI, Docker,
  the packages of your system or the makers themselves, and shows every command
  and its output.
- **GPU hold.** On by default. Services and terminals started from Ximium do not
  see the graphics card, and no model is loaded until you switch the hold off.

![The whole list, light](docs/list-light.png)

## Install

| | Download | Needs |
| --- | --- | --- |
| **Windows** | [Ximium-setup.exe](../../releases/latest/download/Ximium-setup.exe) | Windows 10 or 11, 64 bit |
| **Mac** | [Ximium-mac.dmg](../../releases/latest/download/Ximium-mac.dmg) | macOS 13 or newer, Apple or Intel processor |
| **Ubuntu, Debian, Mint** | [.deb](../../releases/latest/download/Ximium-linux-x64.deb) · [.deb for ARM](../../releases/latest/download/Ximium-linux-arm64.deb) | Ubuntu 22.04, Debian 12 or newer |
| **Fedora, openSUSE** | [.rpm](../../releases/latest/download/Ximium-linux-x64.rpm) · [.rpm for ARM](../../releases/latest/download/Ximium-linux-arm64.rpm) | GTK 3 and WebKitGTK 4.1 |
| **Other Linux** | [.tar.gz](../../releases/latest/download/Ximium-linux-x64.tar.gz) · [.tar.gz for ARM](../../releases/latest/download/Ximium-linux-arm64.tar.gz) | GTK 3 and WebKitGTK 4.1 |

On Linux and Mac one line in a terminal does it all, and brings Ximium up to date
later. [It checks the download](build/install.sh) before it installs it:

```sh
curl -fsSL https://github.com/sFahim-13/ximium/releases/latest/download/install.sh | sh
```

**The first start.** Ximium has no paid certificate yet, so your system may warn
once. On Windows choose "More info" and then "Run anyway". On a Mac open Ximium,
close the message, and choose "Open Anyway" in System Settings under Privacy &
Security. With the line above a Mac does not ask.

## What goes over the internet

There is no account and no tracking. Once a day Ximium asks npm, PyPI, winget,
Homebrew, GitHub and Ollama for newer versions, which can be switched off in the
settings. When you look for something to install, it asks npm, PyPI, winget,
Homebrew, Flathub and Hugging Face for the words you typed, as far as your system
has them. Everything else stays on your computer: in `%LOCALAPPDATA%\Ximium` on
Windows, `~/.local/share/ximium` on Linux and
`~/Library/Application Support/Ximium` on a Mac.

## Build

You need Go 1.27 and Node 22, and first of all the parts of the window:

```sh
(cd frontend && npm ci)
```

| For | On | Also needed | Command |
| --- | --- | --- | --- |
| Windows | Linux, macOS or WSL | [go-winres](https://github.com/tc-hib/go-winres), [NSIS](https://nsis.sourceforge.io) | `build/build.sh 1.2.0 out` |
| Linux | Linux | `libgtk-3-dev`, `libwebkit2gtk-4.1-dev` | `build/linux.sh 1.2.0 out` |
| Mac | macOS | Apple's Command Line Tools, Python 3 | `build/mac.sh 1.2.0 out` |

To work on the window, start it in a browser on a made-up computer:

```sh
(cd frontend && npm run build)
go run ./cmd/devserver                  # http://127.0.0.1:7420
go run ./cmd/devserver -system darwin   # or linux
```

## Test

```sh
go vet ./... && go test ./...
go run ./cmd/devserver -root "$(mktemp -d)" -pace 0.3 &
NODE_PATH=$(npm root -g) node frontend/test/window.mjs   # needs Playwright
```

`ximium --selftest -` checks the list on a real computer (`Ximium.exe --selftest
result.txt` on Windows). GitHub installs Ximium on Windows, three versions of
macOS and six Linux systems for every change, opens its window there, and tries
the one-click installers for real before a release (`test/installers.sh`).

## Where things are

| Folder | What is in it |
| --- | --- |
| `internal/scan` | Finds what is installed. One file for each kind of source |
| `internal/catalog` | What Ximium knows about each tool: how to recognise, install and run it |
| `internal/app` | Services, installers, updates and settings; answers the window |
| `internal/walk`, `internal/ntfs` | Search whole drives for model files |
| `internal/modelfile`, `internal/sqlite` | Read the heads of model files and databases |
| `internal/sys`, `internal/proc`, `internal/shell` | What differs between Windows, Linux and Mac: registry, drives, programs, desktop |
| `internal/fetch` | Downloads and unpacks files and compares their checksums |
| `internal/fixture`, `cmd/devserver` | The made-up computers for tests and development |
| `frontend` | The window, written with Preact |
| `build` | Build scripts, setup, packages and icons |
| `test` | Tests for real computers |

## Made by XIM

Ximium is made by [XIM](https://ximworks.com). Try the demo with sample data in
your browser at [ximworks.com/ximium](https://ximworks.com/ximium).

## Licence

Copyright 2026 the Ximium authors. Ximium is free software under the
[GNU General Public License 3](LICENSE): you may use, change and pass it on, and
whoever passes on a changed version publishes its code under the same licence.
The licences of the parts it is built from come with it: in `licences.txt` next to
the program or inside the app, and on Linux in `/usr/share/doc/ximium`.

Brand icons come from [Lobe Icons](https://github.com/lobehub/lobe-icons) (MIT)
and [Simple Icons](https://simpleicons.org) (CC0). Product names and marks belong
to their owners, and Ximium is not connected with any of them.
