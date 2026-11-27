#!/bin/sh
# Deploy the one-instance board to Cloud Run as paran01d@gmail.com.
# Requires gcloud, a billed project, and an interactive login the first time.
set -eu

account="${ACCOUNT:-paran01d@gmail.com}"
region="${REGION:-asia-southeast1}"
service="${SERVICE:-agent-stage}"
repo="${REPO:-agent-stage}"

active="$(gcloud auth list --filter="account:${account}" --format='value(account)' 2>/dev/null || true)"
if [ "$active" != "$account" ]; then
  echo "log in first: gcloud auth login ${account}" >&2
  exit 1
fi
gcloud config set account "$account"

project="$(gcloud config get-value project 2>/dev/null || true)"
if [ -z "$project" ] || [ "$project" = "(unset)" ]; then
  echo "set a project first: gcloud config set project PROJECT_ID" >&2
  exit 1
fi

echo "project $project  region $region  account $account"

gcloud services enable \
  run.googleapis.com \
  artifactregistry.googleapis.com \
  cloudbuild.googleapis.com \
  secretmanager.googleapis.com \
  storage.googleapis.com \
  --project "$project"

bucket="${BUCKET:-agent-stage-${project}}"
if ! gcloud storage buckets describe "gs://${bucket}" --project "$project" >/dev/null 2>&1; then
  gcloud storage buckets create "gs://${bucket}" \
    --project "$project" \
    --location "$region" \
    --uniform-bucket-level-access \
    || gcloud storage buckets describe "gs://${bucket}" --project "$project" >/dev/null
fi

sa="agent-stage@${project}.iam.gserviceaccount.com"
if ! gcloud iam service-accounts describe "$sa" --project "$project" >/dev/null 2>&1; then
  gcloud iam service-accounts create agent-stage \
    --project "$project" \
    --display-name "agent-stage"
fi
i=0
until gcloud storage buckets add-iam-policy-binding "gs://${bucket}" \
  --member "serviceAccount:${sa}" \
  --role roles/storage.objectAdmin \
  --quiet >/dev/null
do
  i=$((i + 1))
  if [ "$i" -ge 6 ]; then
    echo "bucket ${bucket} not ready for iam" >&2
    exit 1
  fi
  sleep 2
done

if ! gcloud artifacts repositories describe "$repo" --location "$region" --project "$project" >/dev/null 2>&1; then
  gcloud artifacts repositories create "$repo" \
    --project "$project" \
    --location "$region" \
    --repository-format docker
fi

secret="agent-stage-token"
if ! gcloud secrets describe "$secret" --project "$project" >/dev/null 2>&1; then
  token="$(openssl rand -hex 32)"
  printf '%s' "$token" | gcloud secrets create "$secret" --project "$project" --data-file=-
  echo "agent token saved in secret ${secret}"
else
  echo "reusing secret $secret"
fi
gcloud secrets add-iam-policy-binding "$secret" \
  --project "$project" \
  --member "serviceAccount:${sa}" \
  --role roles/secretmanager.secretAccessor \
  --quiet >/dev/null

# Cloud Build deploys the service, so the build identity must act as the runtime account.
# New projects build as the Compute default service account. Older ones use the Cloud Build account.
project_number="$(gcloud projects describe "$project" --format='value(projectNumber)')"
compute_sa="${project_number}-compute@developer.gserviceaccount.com"
cloudbuild_sa="${project_number}@clou.gserviceaccount.com"
if gcloud iam service-accounts describe "$cloudbuild_sa" --project "$project" >/dev/null 2>&1; then
  gcloud iam service-accounts add-iam-policy-binding "$sa" \
    --project "$project" \
    --member "serviceAccount:${cloudbuild_sa}" \
    --role roles/iam.serviceAccountUser \
    --quiet >/dev/null
fi
gcloud iam service-accounts add-iam-policy-binding "$sa" \
  --project "$project" \
  --member "serviceAccount:${compute_sa}" \
  --role roles/iam.serviceAccountUser \
  --quiet >/dev/null
for role in roles/cloudbuild.builds.builder roles/artifactregistry.writer roles/run.admin; do
  gcloud projects add-iam-policy-binding "$project" \
    --member "serviceAccount:${compute_sa}" \
    --role "$role" \
    --quiet >/dev/null
done

# Keep a custom public URL across deploys. Set PUBLIC_URL to override it.
public="${PUBLIC_URL:-}"
if [ -z "$public" ]; then
  public="$(gcloud run services describe "$service" --project "$project" --region "$region" --format=json 2>/dev/null | python3 -c '
import json, sys
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(0)
envs = data.get("spec", {}).get("template", {}).get("spec", {}).get("containers", [{}])[0].get("env") or []
for item in envs:
    if item.get("name") == "STAGE_PUBLIC_URL" and item.get("value"):
        print(item["value"])
        break
' || true)"
fi

env_vars="STAGE_DATA_BUCKET=${bucket}"
if [ -n "$public" ]; then
  env_vars="${env_vars},STAGE_PUBLIC_URL=${public}"
fi

gcloud run deploy "$service" \
  --source . \
  --project "$project" \
  --region "$region" \
  --service-account "$sa" \
  --allow-unauthenticated \
  --max-instances 1 \
  --min-instances 0 \
  --memory 512Mi \
  --timeout 3600 \
  --port 8080 \
  --set-secrets "STAGE_AGENT_TOKEN=${secret}:latest" \
  --set-env-vars "$env_vars"

url="$(gcloud run services describe "$service" --project "$project" --region "$region" --format='value(status.url)')"
if [ -z "$public" ]; then
  public="$url"
  gcloud run services update "$service" \
    --project "$project" \
    --region "$region" \
    --update-env-vars "STAGE_PUBLIC_URL=${public}"
fi

echo
echo "board  $public"
echo "login  stage cloud login --url $public --token \$(gcloud secrets versions access latest --secret $secret --project $project)"
