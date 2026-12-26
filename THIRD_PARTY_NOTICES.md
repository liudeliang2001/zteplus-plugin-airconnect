# Third-Party Notices

This plugin packages and orchestrates pre-built static ARM64 binaries from the
upstream open-source **AirConnect** project in its GitHub Releases (`.rpkg`
artifacts):

- **Project**: [philippe44/AirConnect](https://github.com/philippe44/AirConnect)
- **Version**: `v1.12.8`
- **Binaries**: `airupnp-linux-aarch64-static` (`airupnp`) and `aircast-linux-aarch64-static` (`aircast`)
- **License**: MIT License (`(c) Philippe, philippe_44@outlook.com`, `https://mit-license.org`)
- **Upstream Note**: Upstream AirConnect incorporates third-party audio/codec libraries licensed under their respective open-source licenses; see `https://github.com/philippe44/AirConnect` and run `airupnp -t` / `aircast -t` for full upstream license terms.

The ZTEPlus control plane wrapper (`applet/` + `cmd/airconnect/`) uses Go
standard library only (zero third-party Go modules) and is licensed under the
MIT License ([LICENSE](LICENSE)).
