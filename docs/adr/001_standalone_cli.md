# 001. Ship a standalone CLI with an embedded policy

Status: Accepted

## Context

One developer should be able to try model routing in an existing checkout with their usual coding-agent access. First use should require neither another account nor a local service.

## Decision

Ship one Go executable. Embed the [default policy](../../cmd/thinkgear/defaults/thinkgear.toml) and use the same validator for direct launches, `config init` and release packaging. Store the policy in the user config directory outside the working checkout. On Linux the default is `$XDG_CONFIG_HOME/thinkgear/thinkgear.toml`, falling back to `~/.config/thinkgear/thinkgear.toml`. First use creates it atomically, with owner-only permissions, and preserves any existing file. Invalid policy edits are reported so the user can repair them.

The [release packager](../../scripts/package-release.sh) emits a CGO-free Linux amd64 executable and a POSIX shell installer. The installer stages the download in `~/.local/bin`, verifies its SHA-256 digest over the downloaded bytes before execution, and initializes the user policy. It replaces the executable by a same-directory rename after checks pass. The installer itself comes from a trusted HTTPS release address.

## Consequences

The default path uses local scoring and the agent's existing provider and access. ThinkPixelGear is a standalone experiment in routing preferences. In a governed ThinkPixel integration, ThinkPixelAG would retain run authority, ThinkPixelAR would own the harness and session, ThinkPixelLLMGW would govern model access and credentials, and ThinkPixelTG would govern tool effects. The same authorization boundary would apply to optional classification and local execution.

The [release regression](../../tests/release_install.py) verifies first use and reinstall, checksum mismatch, interrupted HTTPS transfer, concurrent initialization and policy preservation. Run it with Go, Git, Python, curl, OpenSSL, Codex and a populated Go module cache. Bubblewrap can provide the loopback-only namespace.

```sh
bwrap --unshare-user --unshare-net --die-with-parent \
  --ro-bind / / --tmpfs /run --dev /dev --proc /proc --tmpfs /tmp \
  -- env GOCACHE=/tmp/thinkgear-release-go-cache GOPROXY=off \
  python3 tests/release_install.py "$(command -v codex)"
```

To generate a release pair on Linux amd64, pass a version, the intended HTTPS asset directory, and a local output directory to `sh scripts/package-release.sh "$version" "$asset_base_url" "$output_dir"`.
