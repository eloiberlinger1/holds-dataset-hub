# Climbing Holds Dataset Hub

Website to browse the open dataset of 3D-scanned climbing holds
[`setrsoft/climbing-holds`](https://huggingface.co/datasets/setrsoft/climbing-holds) and to contribute to it.

Live at [dataset.setrsoft.com](https://dataset.setrsoft.com/).

## What it does

- Lists the holds with search, filters and a 3D view.
- Shows which holds still need a manufacturer, model or type.
- Lets people logged in with Hugging Face propose a new hold, a better 3D file or better hold details.
- Lets people without an account send a new hold.

## How it works

The website is a static React app that talks to Hugging Face directly:

- It reads `train.jsonl` and `meta/global_index.json` from the `main` branch of the dataset.
- Contributions from logged-in people become pull requests on the `staging` branch of the dataset, opened with the contributor's
  own Hugging Face account. New files go into `pending/<random id>/`. A maintainer reviews them and moves
  accepted work to `main` by hand.
- Holds sent without an account go to a separate program,
  [climbing-holds-dataset-indexer](https://github.com/setrsoft/climbing-holds-dataset-indexer), which stores them in a
  private Hugging Face repository for review.
- The same program rebuilds `train.jsonl` and `meta/global_index.json`.

## Development

Needs Node.js 22.

```bash
npm install
npm run dev      # http://localhost:5173
npm run check    # lint and production build
```

Settings are optional and explained in [`.env.example`](.env.example).

```text
src/
├── pages/        # home page and "add a hold" page
├── components/   # cards, filters, detail panel, 3D viewer
├── contexts/     # Hugging Face login
├── hooks/        # loading the dataset
├── lib/          # Hugging Face requests, uploads, settings
└── types/
```

## Deployment

Every change to the website on `main` is published to GitHub Pages by
[`deploy_registry.yml`](.github/workflows/deploy_registry.yml). It reads the `VITE_*` settings from the
repository's Actions variables or secrets.

## License

The code is under the [MIT license](LICENSE). The dataset has its own license, CC-BY-SA-4.0.
