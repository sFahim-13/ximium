<a href="https://ximworks.com/ximium"><img src="docs/icon.png" width="64" alt="Ximium"></a>

# Ximium by XIM

**All your AI tools. One small window.**

[Website and live demo](https://ximworks.com/ximium) · [Download for Windows](../../releases/latest)

Everything for AI work on a Windows PC in one window: services such as n8n and
ComfyUI, coding agents, local models, packages, runtimes and programs. Ximium
finds what is installed, starts and stops it, updates and removes it, and
installs new tools with one click.

![The list of models, dark](docs/models-dark.png)

## Manage it all in one place

I was having trouble finding all the AI tools and models on my PC. Some came
through npm, some through pip, and every app had its own folder for models.
Sometimes I couldn't even remember if I had already downloaded a model. So I
built Ximium to manage it all in one place.

It is free and open source, and the setup is under 5 MB.

## What it does

- **Finds everything, fast.** It reads files and the registry directly and never
  starts a package manager to build its list. The last list is there the moment
  the window opens, and changes show up by themselves.
- **Services.** Start, stop and open n8n, Ollama, ComfyUI, Open WebUI, Docker
  containers and others, with their ports, logs and memory.
- **Agents.** Claude Code, Codex, Gemini CLI, Cursor and others, and the MCP
  servers they use.
- **Models.** Ollama, LM Studio, Hugging Face and loose model files on every
  drive, with parameters, quantisation and size. It also shows models that lie
  on the disk more than once.
- **Packages.** npm, pnpm, bun, pip, uv, pipx, conda, cargo, go, dotnet, scoop,
  choco and editor extensions.
- **Installs with one click** from winget, npm, PyPI, Docker, Ollama and Hugging
  Face, and shows every command and its output.
- **GPU hold.** On by default. Services and terminals started from Ximium do not
  see the graphics card, and no model is loaded until you switch the hold off.

![The whole list, light](docs/list-light.png)

## Install

Download `Ximium-setup.exe` from the [latest release](../../releases/latest) and
run it. It installs for your user only and needs no
administrator. Windows 10 or 11, 64 bit.

The setup is not signed yet, so Windows may warn at the first start. Choose
"More info" and then "Run anyway".

## What goes over the internet

There is no account and no tracking. Once a day Ximium asks npm, PyPI, winget
and Ollama for newer versions, which can be switched off in the settings. When
you look for something to install, it asks npm, PyPI, winget and Hugging Face
for the words you typed. Everything else stays on the PC, in
`%LOCALAPPDATA%\Ximium`.

## Build

The Windows program is built from Linux, macOS or WSL. You need Go 1.27, Node 22,
[go-winres](https://github.com/tc-hib/go-winres) and, for the setup,
[NSIS](https://nsis.sourceforge.io).

```sh
(cd frontend && npm ci)
build/build.sh 1.1.1 out      # out/Ximium.exe and out/Ximium-setup.exe
```

To work on the window without Windows, start it in a browser on a made-up PC:

```sh
(cd frontend && npm run build)
go run ./cmd/devserver        # http://127.0.0.1:7420
```

## Test

```sh
go vet ./... && go test ./...
go run ./cmd/devserver -root "$(mktemp -d)" -pace 0.3 &
NODE_PATH=$(npm root -g) node frontend/test/window.mjs   # needs Playwright
```

`Ximium.exe --selftest result.txt` checks the list on a real PC.

## Where things are

| Folder | What is in it |
| --- | --- |
| `internal/scan` | Finds what is installed. One file for each kind of source |
| `internal/catalog` | What Ximium knows about each tool: how to recognise, install and run it |
| `internal/app` | Services, installers, updates and settings; answers the window |
| `internal/walk`, `internal/ntfs` | Search whole drives for model files |
| `internal/modelfile`, `internal/sqlite` | Read the heads of model files and databases |
| `internal/sys`, `internal/proc`, `internal/shell` | Windows: registry, drives, programs, desktop |
| `internal/fixture`, `cmd/devserver` | The made-up PC for tests and development |
| `frontend` | The window, written with Preact |
| `build` | Build script, setup and icon |

## Made by XIM

Ximium is made by [XIM](https://ximworks.com). Try the demo with sample data in
your browser at [ximworks.com/ximium](https://ximworks.com/ximium).

## Licence

Copyright 2026 the Ximium authors. Ximium is free software under the
[GNU General Public License 3](LICENSE): you may use, change and pass it on, and
whoever passes on a changed version publishes its code under the same licence.
The licences of the parts it is built from are in `licences.txt`, which the
setup puts next to the program.

Brand icons come from [Lobe Icons](https://github.com/lobehub/lobe-icons) (MIT)
and [Simple Icons](https://simpleicons.org) (CC0). Product names and marks belong
to their owners, and Ximium is not connected with any of them.
