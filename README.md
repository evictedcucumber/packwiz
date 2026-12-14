# packwiz

A fork of [packwiz/packwiz](https://github.com/packwiz/packwiz), a command line tool for creating Minecraft modpacks as version-controllable TOML metadata instead of JAR files. This fork supports only Modrinth as a mod source, and its pack-format is incompatible with upstream packwiz.

## Features

- Git-friendly TOML metadata for a pack's mods and config files
- Adding and updating mods from Modrinth, with dependencies and server-only or client-only handling
- Checking a pack and fixing what can be fixed
- Exporting to Modrinth packs and server packs
- Versioned releases with an automatic changelog, and git commits following conventional commits
- An interface in the terminal for all of the above

## Installation

This fork does not currently publish prebuilt binaries, so install from source:

1. Install Go 1.26 or newer from https://golang.org/dl/
2. Run `go install github.com/evictedcucumber/packwiz@latest`

Alternatively, if you use Nix, a flake is provided (see [flake.nix](flake.nix)): `nix build` builds `./result/bin/packwiz`, and `nix run` runs it.

## Quick start

In an empty folder:

```sh
packwiz init                        # create the pack
packwiz mr add <url or slug>        # add a mod from Modrinth, with its dependencies
packwiz mr export                   # write a .mrpack
```

## Usage

Run `packwiz` in a pack's folder to open the terminal interface; press `?` for its keys. Run `packwiz <command> --help` for what each command does and its options.
