# Releasing AMASE

Run **AMASE release** from the repository's Actions tab to build candidates and check Linux amd64 reproducibility. `dry_run` defaults to `true`. Manual runs only build candidates.

A maintainer creates an annotated tag on the verified release commit and pushes that tag to `origin`. The tag push is the publication step and must be done by a human. Replace `X.Y.Z` with the release version.

```sh
git tag -a amase/vX.Y.Z -m "AMASE vX.Y.Z"
git push origin refs/tags/amase/vX.Y.Z
```

The workflow builds the UI once and embeds it in six binaries (Linux, macOS, and Windows, each for amd64 and arm64). It checks that two independent Linux amd64 builds have matching SHA-256 hashes, then publishes the binaries and `SHA256SUMS` to GitHub Releases. Each binary has a GitHub build provenance attestation.

## Verify a release

Download the binaries and `SHA256SUMS` into the same directory. Run the checksum check and verify the provenance of the binary you intend to use. The second command uses Linux amd64 as an example.

```sh
sha256sum -c SHA256SUMS
gh attestation verify amase-linux-amd64 --repo its-aryansingh/AMASE
```

On Linux or macOS, set the downloaded binary's executable bit with `chmod +x`. To repeat the reproducibility check locally, build the UI with `npm ci` and `npm run build` in `ui/`. From the repository root, run `sh amase/scripts/repro-check.sh X.Y.Z` or, in PowerShell, `./amase/scripts/repro-check.ps1 -Version X.Y.Z`. Use the same Go patch version and UI build inputs to compare with a release binary.
