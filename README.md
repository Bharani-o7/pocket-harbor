# Pocket Harbor

A console-style Windows app for playing the PSP games you own. It also lists PS2
and PS3 games and starts them in PCSX2 and RPCS3, which you install yourself.

![The free homebrew page](<Pocket Harbor/GitHub/docs/homebrew.png>)

No games, BIOS files or firmware are included. Use games you own.

## Run it

Download this repository (Code, Download ZIP), extract it, and open
`Pocket Harbor/PocketHarbor.exe`. It needs Windows 10 or 11 with Microsoft Edge or
Google Chrome. Windows may warn about an unknown publisher, because it isn't signed.

## Features

- Keyboard, mouse and Xbox controller support, with keys you can change for each game
- Continues each game where you left it
- Fast forward (hold Tab) and rewind (hold B)
- Play time, and automatic save backups to a folder you choose
- Four free homebrew games to download from their authors' pages

See [README.txt](<Pocket Harbor/README.txt>) for how to use it.

## What is in here

- `Pocket Harbor`: the app, ready to run
- `Pocket Harbor/GitHub/app`: the menu, written in Go
- `Pocket Harbor/GitHub/core/harbor-core.patch`: our changes to the PPSSPP 2.0.2 emulator
- `Pocket Harbor/GitHub/core/mingw.cmake`: the toolchain file for building it

## Build

The paths below are inside `Pocket Harbor/GitHub`.

The menu, with Go 1.27:

    cd app
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H windowsgui -s -w" -o PocketHarbor.exe .

The emulator, with CMake, Ninja and llvm-mingw 20261215 (change the paths in
`core/mingw.cmake` to match yours):

    git clone --branch v2.0.2 --recurse-submodules https://github.com/hrydgard/ppsspp
    cd ppsspp && git apply --binary ../core/harbor-core.patch
    cmake -B build -G Ninja -DCMAKE_BUILD_TYPE=Release -DUSE_DISCORD=OFF -DCMAKE_TOOLCHAIN_FILE=../core/mingw.cmake -DCMAKE_EXE_LINKER_FLAGS=-static
    ninja -C build

Put the result at `System/core/HarborCore.exe` next to `PocketHarbor.exe`, with
PPSSPP's `assets` folder beside it.

## Credits and license

The emulator is a modified version of [PPSSPP](https://github.com/hrydgard/ppsspp),
copyright (c) 2012- PPSSPP Project, Henrik Rydgård and contributors, changed in
December 2026. This is not an official PPSSPP build. Everything here is free
software under the GNU GPL 2.0 or later (see [LICENSE](LICENSE)), except the
homebrew pictures in `Pocket Harbor/GitHub/app/shelf`, which belong to those games and use their licenses.

PSP is a trademark of Sony. This project is not affiliated with Sony.
