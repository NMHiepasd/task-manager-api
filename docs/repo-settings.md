# Repository Settings & Branch Protection (`main`)

This document records the required GitHub repository settings and branch protection rules for `main` to enforce CI guardrails before merge.

## Branch Protection Rules (`main`)

Configure under **GitHub → Settings → Branches → Branch protection rules** (or **Rulesets**):

- **Branch name pattern:** `main`
- **Pull requests:**
  - Require a pull request before merging (`true`)
  - Dismiss stale pull request approvals when new commits are pushed (`true`)
- **Required status checks before merging:**
  - Require branches to be up to date before merging (`true`)
  - Required checks:
    - `Code Linting`
    - `Security Vulnerability Scan`
    - `Secret Detection (Gitleaks)`
    - `Docs Link Check`
    - `Compose Config Validation`
    - `Tests & Migrations`
    - `Build & Package Docker Image`
    - `Analyze (Go)` (CodeQL)
    - `ZAP Baseline Passive Scan (OpenAPI)` (DAST Baseline)
- **History & Push Safety:**
  - Require linear history (`true`)
  - Allow force pushes (`false`)
  - Allow deletions (`false`)

## Verification

Repository administrators can verify active protection via GitHub CLI:

```bash
gh api repos/NMHiepasd/task-manager-api/branches/main/protection
```
