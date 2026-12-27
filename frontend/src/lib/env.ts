/**
 * Centralized environment configuration.
 * Values come from Vite env (e.g. .env or GitHub Actions secrets at build time).
 * Uploads use the token of the visitor's Hugging Face OAuth session.
 * Anonymous contributions are routed through a backend endpoint (VITE_ANONYMOUS_UPLOAD_URL).
 * Empty strings (e.g. unset GitHub secrets) fall back to defaults.
 */

function orDefault(value: string | undefined, fallback: string): string {
  return typeof value === 'string' && value.length > 0 ? value : fallback
}

export const HF_DATASET_REPO_ID = orDefault(
  import.meta.env.VITE_HF_DATASET_REPO_ID,
  'setrsoft/climbing-holds',
)
export const HF_REVISION = orDefault(import.meta.env.VITE_HF_REVISION, 'main')
/** Backend endpoint for anonymous hold contributions. Empty = feature disabled. */
export const ANONYMOUS_UPLOAD_URL = orDefault(
  import.meta.env.VITE_ANONYMOUS_UPLOAD_URL,
  '',
)
/** HuggingFace OAuth App client ID. Empty = OAuth login button disabled. */
export const HF_OAUTH_CLIENT_ID = orDefault(
  import.meta.env.VITE_HF_OAUTH_CLIENT_ID,
  '',
)
/** Whether the website loads the catalogue from the backend. False on the static GitHub Pages build. */
export const HAS_BACKEND = import.meta.env.VITE_BACKEND === 'true'
