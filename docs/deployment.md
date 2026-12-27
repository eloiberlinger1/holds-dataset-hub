# Deployment

## Today: GitHub Pages

`dataset.setrsoft.com` is the static website from `frontend/`, published by
[`deploy_registry.yml`](../.github/workflows/deploy_registry.yml) on every change on `main`. The backend is not live.

## Coolify

Create a new Docker Compose resource for this repository. It is separate from the SetRsoft resource and has its own
database.

1. Compose file: `/docker-compose.prod.yml`.
2. Settings:

   | Name | |
   | --- | --- |
   | `POSTGRES_PASSWORD` | Required. Create it with `openssl rand -hex 32`. It only takes effect when the database is created. |
   | `PUBLIC_URL` | Address of the website, for example `https://dataset.setrsoft.com`. Default `https://dataset.setrsoft.com`. |
   | `VITE_HF_OAUTH_CLIENT_ID` | Client ID of the Hugging Face OAuth app. Public. |
   | `VITE_ANONYMOUS_UPLOAD_URL` | Service that receives holds sent without an account. Public. |

3. Give the domain to `hub-web`, port 80. `hub-backend` and `hub-db` must not have one.
4. Turn on daily backups before the database holds real votes, and try to restore one. The database is the only place
   where votes are kept.
5. After the first start, copy the votes of the old website into the database. Do it once more just before the domain
   moves, for votes made in the meantime. The container has no shell, so run this on the server itself:

   ```bash
   docker exec <hub-backend container> /hub import-votes
   ```

Test on another domain first. `dataset.setrsoft.com` moves by changing its DNS record, and removing the custom domain
from GitHub Pages afterwards.

`scripts/check-production-stack.sh` builds and starts this file on your computer, checks it and removes it again.
