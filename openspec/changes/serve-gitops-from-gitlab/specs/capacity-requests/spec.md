# capacity-requests Specification

## REMOVED Requirements

### Requirement: Accepted requests return to GitHub
**Reason**: GitLab's `main` is the source of what is provisioned; accepted requests belong to it and not to the public repository.
**Migration**: `scripts/gitlab.sh push` merges GitHub's `main` into GitLab's (`gitops-source`), and `scripts/gitlab.sh backup` keeps a copy.
