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
BACKUP_TIMEOUT_SECONDS ?= 7200
RESTORE_TIMEOUT_SECONDS ?= 3600
ENV_FILE ?= deploy/gke/.env.local
API_HOST ?= api.aggro.pro
CONSOLE_HOST ?= console.aggro.pro
CONSOLE_NAMESPACES ?= public,cardano,postgres,cnpg-system,cert-manager
CONSOLE_OGMIOS_CIDRS ?=
STOREFRONT_HOST ?= aggro.pro
MEDIA_BUCKET ?= $(PROJECT)-nft-market-media
BACKUP_BUCKET ?= $(PROJECT)-nft-market-pg-backups
DB_SIZE ?= 200Gi
API_REPLICAS ?= 2
POOLER_INSTANCES ?= 2
CONTRACT_RELEASE ?=
REPLAY_ID ?=
REPLAY_SLOT ?=
OPERATOR_RESOURCE_PROFILE ?= deploy/gke/operator-resources/production.json
OPERATOR_PREVIOUS_SNAPSHOT ?=
PYTHON ?= python3

# Values travel as argv data. Env files are parsed literally by Python, never sourced.
# Escape literal single quotes before passing operator arguments to the shell.
quote = '$(subst ','"'"',$(1))'
OPS = $(PYTHON) deploy/gke/tools/operations.py
ARGS = --console-host $(call quote,$(CONSOLE_HOST)) --console-namespaces $(call quote,$(CONSOLE_NAMESPACES)) --console-ogmios-cidrs $(call quote,$(CONSOLE_OGMIOS_CIDRS)) --project $(call quote,$(PROJECT)) --region $(call quote,$(REGION)) --cluster $(call quote,$(CLUSTER)) --registry $(call quote,$(REGISTRY)) --context $(call quote,$(CONTEXT)) --version $(call quote,$(VERSION)) --platform $(call quote,$(PLATFORM)) --platforms $(call quote,$(PLATFORMS)) --build-timeout-seconds $(call quote,$(BUILD_TIMEOUT_SECONDS)) --backup-timeout-seconds $(call quote,$(BACKUP_TIMEOUT_SECONDS)) --restore-timeout-seconds $(call quote,$(RESTORE_TIMEOUT_SECONDS)) --env-file $(call quote,$(ENV_FILE)) --api-host $(call quote,$(API_HOST)) --storefront-host $(call quote,$(STOREFRONT_HOST)) --media-bucket $(call quote,$(MEDIA_BUCKET)) --backup-bucket $(call quote,$(BACKUP_BUCKET)) --db-size $(call quote,$(DB_SIZE)) --api-replicas $(call quote,$(API_REPLICAS)) --pooler-instances $(call quote,$(POOLER_INSTANCES)) --release-path $(call quote,$(CONTRACT_RELEASE)) --replay-id $(call quote,$(REPLAY_ID)) --replay-slot $(call quote,$(REPLAY_SLOT)) --operator-resource-profile $(call quote,$(OPERATOR_RESOURCE_PROFILE)) --operator-previous-snapshot $(call quote,$(OPERATOR_PREVIOUS_SNAPSHOT))
TARGETS = console-render console-bootstrap console-infra console-secrets console-image-build console-image-push console-release console-migrate deploy-console doctor infra-plan infra-bootstrap gke-credentials deploy-infra deploy-operators operator-resource-report operator-lease-report image-build image-push release secrets deploy deploy-indexers deploy-api status backup-check restore-check rollback render replay-start replay-status replay-verify replay-resume replay-cutover replay-finish
.PHONY: $(TARGETS)
$(TARGETS):
	@$(OPS) $@ $(ARGS)

# The dedicated cleanup tool renders offline by default. Installation leaves
# a suspended dry-run CronJob; activation is an explicit later operator action.
REGISTRY_CLEANUP_IMAGE ?=
REGISTRY_CLEANUP_REPOSITORY ?= nft-market
REGISTRY_CLEANUP_TARGETS = registry-cleanup-render registry-cleanup-install registry-cleanup-activate registry-cleanup-suspend
.PHONY: $(REGISTRY_CLEANUP_TARGETS)
$(REGISTRY_CLEANUP_TARGETS):
	@$(PYTHON) deploy/gke/tools/registry_retention_deploy.py $(patsubst registry-cleanup-%,%,$@) --image $(call quote,$(REGISTRY_CLEANUP_IMAGE)) --project $(call quote,$(PROJECT)) --region $(call quote,$(REGION)) --repository $(call quote,$(REGISTRY_CLEANUP_REPOSITORY)) --cluster $(call quote,$(CLUSTER)) --context $(call quote,$(CONTEXT))
