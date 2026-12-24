# The image of the Terraform jobs: a job has no outbound network, so the providers are in
# it, where terraform looks before any registry. Built by scripts/platform.sh.
ARG TERRAFORM_VERSION
FROM hashicorp/terraform:${TERRAFORM_VERSION}
COPY providers /usr/share/terraform/plugins
