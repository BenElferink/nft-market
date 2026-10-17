PROJECT ?= ben-gcloud
REGION ?= us-central1
CLUSTER ?= aggro
REGISTRY ?= us-central1-docker.pkg.dev/$(PROJECT)/nft-market
# Build/push all three repositories: public-api, cardano-chain-indexer,
# cardano-market-indexer. Deploy targets select each service's recorded digest.
CONTEXT ?= gke_$(PROJECT)_$(REGION)_$(CLUSTER)
VERSION ?=
PLATFORM ?= linux/arm64
PLATFORMS ?= linux/amd64,linux/arm64
BUILD_TIMEOUT_SECONDS ?= 1800
ENV_FILE ?= deploy/gke/.env.local
API_HOST ?= api.aggro.pro
STOREFRONT_HOST ?= aggro.pro
# deploy-console rolls only the extra admin-console digest.
CONSOLE_HOST ?= console.aggro.pro
MEDIA_BUCKET ?= $(PROJECT)-nft-market-media
BACKUP_BUCKET ?= $(PROJECT)-nft-market-pg-backups
DB_SIZE ?= 200Gi
CONTRACT_RELEASE ?=
REPLAY_ID ?=
REPLAY_SLOT ?=
OPERATOR_RESOURCE_PROFILE ?= deploy/gke/operator-resources/baseline.json
OPERATOR_PREVIOUS_SNAPSHOT ?=
PYTHON ?= python3

# Values travel as argv data. Env files are parsed literally by Python, never sourced.
# Escape literal single quotes before passing operator arguments to the shell.
quote = '$(subst ','"'"',$(1))'
OPS = $(PYTHON) deploy/gke/tools/operations.py
ARGS = --project $(call quote,$(PROJECT)) --region $(call quote,$(REGION)) --cluster $(call quote,$(CLUSTER)) --registry $(call quote,$(REGISTRY)) --context $(call quote,$(CONTEXT)) --version $(call quote,$(VERSION)) --platform $(call quote,$(PLATFORM)) --platforms $(call quote,$(PLATFORMS)) --build-timeout-seconds $(call quote,$(BUILD_TIMEOUT_SECONDS)) --env-file $(call quote,$(ENV_FILE)) --api-host $(call quote,$(API_HOST)) --storefront-host $(call quote,$(STOREFRONT_HOST)) --console-host $(call quote,$(CONSOLE_HOST)) --media-bucket $(call quote,$(MEDIA_BUCKET)) --backup-bucket $(call quote,$(BACKUP_BUCKET)) --db-size $(call quote,$(DB_SIZE)) --release-path $(call quote,$(CONTRACT_RELEASE)) --replay-id $(call quote,$(REPLAY_ID)) --replay-slot $(call quote,$(REPLAY_SLOT)) --operator-resource-profile $(call quote,$(OPERATOR_RESOURCE_PROFILE)) --operator-previous-snapshot $(call quote,$(OPERATOR_PREVIOUS_SNAPSHOT))
TARGETS = doctor infra-plan infra-bootstrap gke-credentials deploy-infra deploy-operators operator-resource-report operator-lease-report image-build image-push release secrets deploy deploy-indexers deploy-api deploy-console status backup-check restore-check rollback render replay-start replay-status replay-verify replay-resume replay-cutover replay-finish
.PHONY: $(TARGETS)
$(TARGETS):
	@$(OPS) $@ $(ARGS)
