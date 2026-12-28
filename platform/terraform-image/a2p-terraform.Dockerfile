# The image of the jobs of a2p-terraform. A job has no outbound network and takes no code from a request, so the
# program, every version of the root modules and their providers are in it. Built by scripts/platform.sh.
ARG TERRAFORM_VERSION
FROM hashicorp/terraform:${TERRAFORM_VERSION}
COPY providers /providers
COPY modules /modules
COPY a2p-terraform /usr/local/bin/
