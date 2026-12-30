# Cutover build and staging helper

`build_and_stage_cutover.py` builds and stages the cutover image without touching production containers.

```bash
python scripts/ext-cutover/build_and_stage_cutover.py build
python scripts/ext-cutover/build_and_stage_cutover.py save-tar --output <path.tar.gz>
python scripts/ext-cutover/build_and_stage_cutover.py check-nodes --output build-artifacts/nodes-check.json
python scripts/ext-cutover/build_and_stage_cutover.py distribute-only --tar <path.tar.gz>
```

- `build` exports `git archive` of the requested commit (default `main`) into a clean temp directory, writes `VERSION`, builds `new-api-local:ext-rc53-06d1b71de.1`, verifies `--version`, and records image metadata under `build-artifacts/`.
- `save-tar` saves the image as gzip tar and writes a `.sha256` sidecar.
- `check-nodes` is read-only and inspects the five production nodes (image ID, NODE_TYPE, BATCH_UPDATE_ENABLED, compose labels, disk, Tokyo Nginx sha256/nginx -t). Node `162` sudo uses `NODE_162_SUDO_PASSWORD` from the environment.
- `distribute-only` uploads a tar, verifies sha256, runs `docker load`, and verifies the loaded image ID. It never changes compose files or container lifecycle.
