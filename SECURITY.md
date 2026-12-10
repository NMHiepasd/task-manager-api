# Security Policy

## Supported Versions

| Version | Supported |
| :--- | :--- |
| `1.2.x` | Yes |
| `< 1.2.1` | No (upgrade to `v1.2.1+`) |

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities.

Instead, report suspected vulnerabilities privately via **GitHub Security Advisories** (`Security` → `Advisories` → `Report a vulnerability`) on this repository, including:
- A clear description of the issue and affected endpoint or component.
- Steps to reproduce or a minimal proof-of-concept.
- Any suggested remediation if known.

You can expect an initial acknowledgement within **72 hours** and a remediation plan once the issue is reproduced.

For architecture-level security controls and historical scan results, see [`docs/security.md`](docs/security.md).

## Verifying Container Images & SBOM Attestations

Published GHCR container images are signed keyless via **Cosign (Sigstore OIDC)** and include an attached **SPDX SBOM** attestation (`--type spdxjson`). Always pull and verify images by immutable **digest**:

```bash
IMAGE_DIGEST="ghcr.io/nmhiepasd/task-manager-api@sha256:<digest>"

# 1. Pull image by immutable digest
docker pull "${IMAGE_DIGEST}"

# 2. Verify container signature
cosign verify \
  --certificate-identity-regexp="https://github.com/NMHiepasd/task-manager-api/.github/workflows/ci.yml@.*" \
  --certificate-oidc-issuer="https://token.actions.githubusercontent.com" \
  "${IMAGE_DIGEST}"

# 3. Verify attached SPDX SBOM attestation
cosign verify-attestation \
  --type spdxjson \
  --certificate-identity-regexp="https://github.com/NMHiepasd/task-manager-api/.github/workflows/ci.yml@.*" \
  --certificate-oidc-issuer="https://token.actions.githubusercontent.com" \
  "${IMAGE_DIGEST}"
```
