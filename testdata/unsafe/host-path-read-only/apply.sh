# A read-only bind of a host folder, for files the host produces. kitlint
# refuses it like any host path: the app reads the host's files through a
# named volume that the platform creates ("Reading files the host produces"
# in docs/RECIPES.md).
perl -0pi -e 's{(      - \S+_data:/data\n)}{$1      - /var/lib/vps-evidence/app:/evidence:ro\n}' deploy/apps/*/docker-compose.yml
