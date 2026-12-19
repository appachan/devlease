# devlease

devlease leases Android emulators and iOS simulators to multiple sessions (such as Claude Code sessions) on one Mac, so that they can share devices without getting in each other's way.

devlease runs only on macOS on Apple Silicon.

## Install

Download the binary from the latest release with the [GitHub CLI](https://cli.github.com/), and verify that it was built by this repository's workflow:

```sh
gh release download --repo appachan/devlease --pattern devlease-darwin-arm64
gh attestation verify devlease-darwin-arm64 --repo appachan/devlease
chmod +x devlease-darwin-arm64
mv devlease-darwin-arm64 ~/.local/bin/devlease  # or any directory on your PATH
```

## Usage

devlease is meant to be used by AI agents. Give your agent the output of `devlease --help`, and tell it to read the documents with `devlease docs`.

## License

[MIT](LICENSE)
