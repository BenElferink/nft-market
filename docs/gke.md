# GKE Autopilot for the Aggro indexer

The storefront stays on Vercel. Postgres, the chain indexer, and the market indexer run on a GKE Autopilot cluster. The database starts empty: chain discovery begins at height `-1`, and market venues begin at `wait`.

Chain discovery begins at height `-1` (the next block is 0). Market venues begin at `wait`. Collection titles, logos, and banners are empty until someone saves them again in the app. The live site stays empty until the workers write rows. Market listings can show up before the chain walk finishes; the two pipelines do not wait for each other.

Both pipelines are scheduled. Kubernetes CronJobs `chain-index` and `market-index` enqueue a start every day at 00:00 UTC. Fillers inside the workers keep the work moving between those kicks.

## 0. Install gcloud

On macOS:

```bash
brew install --cask gcloud-cli
```

If that cask name is missing, use `brew install --cask google-cloud-sdk`.

Then:

```bash
gcloud init
gcloud auth login
gcloud components install gke-gcloud-auth-plugin
export USE_GKE_GCLOUD_AUTH_PLUGIN=True
```

`gcloud components install` fails on some Homebrew installs. In that case install the plugin with `gcloud components install gke-gcloud-auth-plugin --quiet` after `gcloud components update`, or follow the message Homebrew prints. `kubectl` from `gcloud components install kubectl` is optional; GKE's `get-credentials` needs the auth plugin either way.

Confirm:

```bash
gcloud version
gcloud auth list
```

## 1. Project and APIs

Pick a project id and a region. `us-central1` is the default below. Use the region closest to the Demeter Kupo and Ogmios port.

```bash
export PROJECT=REPLACE_PROJECT
export REGION=us-central1
export CLUSTER=aggro

gcloud projects create "$PROJECT" --name="Aggro indexer"
gcloud config set project "$PROJECT"
gcloud billing accounts list
gcloud billing projects link "$PROJECT" --billing-account=BILLING_ACCOUNT_ID

gcloud services enable \
  container.googleapis.com \
  compute.googleapis.com \
  artifactregistry.googleapis.com \
  cloudbuild.googleapis.com \
  storage.googleapis.com \
  iam.googleapis.com
```

Skip `projects create` if the project already exists. Billing has to be linked or Autopilot will refuse to create the cluster.

## 2. Cluster, registry, and address

```bash
gcloud container clusters create-auto "$CLUSTER" --region "$REGION"
gcloud container clusters get-credentials "$CLUSTER" --region "$REGION"

gcloud artifacts repositories create aggro \
  --repository-format=docker \
  --location="$REGION" \
  --description="Aggro indexer"

PROJECT_NUMBER=$(gcloud projects describe "$PROJECT" --format='value(projectNumber)')
gcloud artifacts repositories add-iam-policy-binding aggro \
  --location="$REGION" \
  --member="serviceAccount:${PROJECT_NUMBER}-compute@developer.gserviceaccount.com" \
  --role="roles/artifactregistry.reader"
gcloud projects add-iam-policy-binding "$PROJECT" \
  --member="serviceAccount:${PROJECT_NUMBER}@cloudbuild.gserviceaccount.com" \
  --role="roles/artifactregistry.writer"

gcloud compute addresses create aggro-pooler --region "$REGION"
export POOLER_IP=$(gcloud compute addresses describe aggro-pooler --region "$REGION" --format='value(address)')
echo "$POOLER_IP"
```

## 3. Image

From the repo root. Cloud Build does not need a local Docker install.

```bash
gcloud builds submit \
  --tag "${REGION}-docker.pkg.dev/${PROJECT}/aggro/indexer:${TAG}" \
  -f apps/indexer/Dockerfile .
```

Set `newTag` in [deploy/gke/kustomization.yaml](../deploy/gke/kustomization.yaml) to that same `${TAG}` (a git sha or image digest, not `latest`). Apply the schema once with [deploy/gke/migrate-job.yaml](../deploy/gke/migrate-job.yaml) before the workers start. The indexer Deployments do not migrate on boot.

## 4. CloudNativePG

```bash
kubectl apply --server-side -f \
  https://raw.githubusercontent.com/cloudnative-pg/cloudnative-pg/release-1.25/releases/cnpg-1.25.1.yaml
```

If that URL 404s, open the CloudNativePG 1.25 releases and apply that version's `cnpg-*.yaml`.

```bash
kubectl apply -k deploy/gke
kubectl -n aggro wait --for=condition=Ready cluster/aggro-pg --timeout=600s
kubectl -n aggro get svc
```

The pooler Service should show `EXTERNAL-IP` equal to `$POOLER_IP`. Postgres listens only inside the cluster at `aggro-pg-rw.aggro.svc`. The public address is PgBouncer in transaction mode, TLS required, role `aggro_app` only. The pooler pod checks TCP 5432 before it is Ready. Indexer workers serve `/healthz` and `/readyz` on port 8080.

Patch backups in section 8 before the first indexer write. A cluster without that patch has no WAL archive.

If the operator pods are rejected by Autopilot admission, stop and use the fallback in section 9. Do not switch this database to Cloud SQL.

## 5. Indexer secret

```bash
PASS=$(kubectl -n aggro get secret aggro-pg-app -o jsonpath='{.data.password}' | base64 -d)
kubectl -n aggro get secret aggro-pg-ca -o jsonpath='{.data.ca\.crt}' | base64 -d > /tmp/aggro-ca.crt

kubectl -n aggro create secret generic indexer-env \
  --from-literal=NEXT_PUBLIC_NETWORK=mainnet \
  --from-literal=DATABASE_URL="postgresql://aggro_app:${PASS}@aggro-pg-rw.aggro.svc:5432/aggro" \
  --from-literal=DATABASE_SSL_SERVERNAME=aggro-pg-rw.aggro.svc \
  --from-file=DATABASE_SSL_CA=/tmp/aggro-ca.crt \
  --from-literal=KUPO_URL='https://YOUR_KUPO' \
  --from-literal=KUPO_API_KEY='YOUR_KEY' \
  --from-literal=OGMIOS_URL='https://YOUR_OGMIOS' \
  --from-literal=OGMIOS_API_KEY='YOUR_KEY' \
  --from-literal=BLOCKFROST_PROJECT_ID_MAINNET='YOUR_KEY'
rm /tmp/aggro-ca.crt
```

If the app secret is not named `aggro-pg-app`, list secrets with `kubectl -n aggro get secrets` and use the one whose `username` key is `aggro_app`. Do not print `PASS`.

Restart the workers so they pick up the secret if you created it after the first apply:

```bash
kubectl -n aggro rollout restart deploy/indexer-coordinator deploy/indexer-items
kubectl -n aggro rollout status deploy/indexer-coordinator
kubectl -n aggro rollout status deploy/indexer-items
```

`indexer-coordinator` is one replica and is the only process that claims `chain-indexer-discover`, so there is one block walker. `indexer-items` (two replicas) runs `chain-indexer-asset` and `market-indexer-item`.

## 6. Vercel

The storefront reads and writes Postgres through the public pooler. Set Production env:

- `DATABASE_URL` = `postgresql://aggro_app:PASSWORD@POOLER_IP:5432/aggro`
- `DATABASE_SSL_CA` = the same CA file (the certificate text)
- `PG_POOL_MAX` = `1`
- Do not set `DATABASE_SSL_SERVERNAME` on Vercel. The load balancer IP is not a name on the certificate. The app checks the CA and skips the hostname check when `DATABASE_SSL_SERVERNAME` is unset.
- Keep `KUPO_URL`, `KUPO_API_KEY`, and Ogmios or Blockfrost for wallet holdings and transaction submit.
- Catalog env is `DATABASE_URL` and `DATABASE_SSL_CA`. Delete unused catalog secrets left on the Vercel project.

The new storefront deploy has no indexer crons. Delete older production deployments so a leftover queue consumer cannot start. Disable project crons if they are still enabled:

```bash
curl -X PATCH "https://api.vercel.com/v1/projects/prj_39lg4pGgePRDQ0oiHCKkhC0QqSQS/crons?teamId=team_3GVES5fsdoRC0Tby8vFJkpSs" \
  -H "Authorization: Bearer $VERCEL_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled": false}'
```

The pooler port is on the internet. The password is the CloudNativePG-generated `aggro_app` password, TLS is required, and that role is not a superuser. Treat the password as a production secret.

## 7. Start both indexers

The daily CronJobs are the steady kick. Run them once now so you do not wait until 00:00 UTC:

```bash
kubectl -n aggro create job --from=cronjob/chain-index chain-index-now
kubectl -n aggro create job --from=cronjob/market-index market-index-now
kubectl -n aggro logs job/chain-index-now
kubectl -n aggro logs job/market-index-now
kubectl -n aggro logs deploy/indexer-coordinator --tail=50
```

A healthy chain kick logs `pipeline=chain`. A healthy market kick logs `pipeline=market`. The coordinator log should show `chain-start` and `market-start`, then `discover-blocks` and market scans. Height moves forward from `-1`. It does not jump to a later block.

## 8. Backups

A lost disk means walking the chain from genesis again. After the cluster is Ready:

```bash
export BUCKET="${PROJECT}-aggro-pg-backup"
gcloud storage buckets create "gs://${BUCKET}" --location="$REGION"
gcloud iam service-accounts create aggro-pg-backup --display-name="Aggro Postgres backup"
gcloud storage buckets add-iam-policy-binding "gs://${BUCKET}" \
  --member="serviceAccount:aggro-pg-backup@${PROJECT}.iam.gserviceaccount.com" \
  --role="roles/storage.objectAdmin"

SA=$(kubectl -n aggro get pod -l cnpg.io/cluster=aggro-pg -o jsonpath='{.items[0].spec.serviceAccountName}')
gcloud iam service-accounts add-iam-policy-binding \
  "aggro-pg-backup@${PROJECT}.iam.gserviceaccount.com" \
  --role="roles/iam.workloadIdentityUser" \
  --member="serviceAccount:${PROJECT}.svc.id.goog[aggro/${SA}]"
kubectl -n aggro annotate serviceaccount "$SA" \
  "iam.gke.io/gcp-service-account=aggro-pg-backup@${PROJECT}.iam.gserviceaccount.com" \
  --overwrite
```

Put the bucket name into [deploy/gke/backup-patch.yaml](../deploy/gke/backup-patch.yaml), then:

```bash
kubectl -n aggro patch cluster aggro-pg --type merge --patch-file deploy/gke/backup-patch.yaml
```

## 9. Fallback if Autopilot rejects CloudNativePG

Do this instead of section 4, not in addition to it.

Create a self-signed certificate whose SAN includes the in-cluster DNS name, then the password secret:

```bash
openssl req -x509 -newkey rsa:2048 -nodes -days 825 \
  -keyout /tmp/aggro.key -out /tmp/aggro.crt \
  -subj "/CN=aggro-pg-rw.aggro.svc" \
  -addext "subjectAltName=DNS:aggro-pg-rw.aggro.svc,DNS:aggro-pg-rw,IP:${POOLER_IP}"
kubectl -n aggro create namespace aggro --dry-run=client -o yaml | kubectl apply -f -
kubectl -n aggro create secret tls aggro-pg-tls --cert=/tmp/aggro.crt --key=/tmp/aggro.key
kubectl -n aggro create secret generic aggro-pg-app --from-literal=password="$(openssl rand -base64 24)"
```

Keep `/tmp/aggro.crt` until `indexer-env` is created (section 5). Use it as `DATABASE_SSL_CA`. Then `rm /tmp/aggro.key /tmp/aggro.crt`.

```bash
kubectl apply -k deploy/gke/fallback
```

The fallback Service is still named `aggro-pg-rw`. Vercel uses the pooler IP and that certificate as `DATABASE_SSL_CA`. There is no CloudNativePG backup in this mode.

## Local Postgres

```bash
docker compose -f deploy/docker-compose.yml up -d
DATABASE_URL=postgresql://aggro:aggro@127.0.0.1:5432/aggro pnpm db:migrate
```

Without `DATABASE_URL`, preview `pnpm dev` still uses the seed catalog. Production and mainnet do not.
