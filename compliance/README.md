# Compliance

An app whose `app.yaml` says `data_class: health` holds sensitive
information about identifiable people, such as health records. Before it
holds real sensitive information, the server it runs on must meet the
platform's tripwire: hosting in the jurisdiction the server's compliance pack requires, TOTP for administrators, and encryption at rest. The server repo's compliance pack sets these out.

Once those safeguards are in place, record them in
`compliance/health-attestation.md` with the name of the server and the date,
and have the repository's owner approve the change. Until that file exists,
every page of the app carries a banner stating that it is a prototype and
must not hold real sensitive information, and every CI run gives the same warning. Nothing
is blocked: prototypes can be built and shown.

This folder is listed in CODEOWNERS, as is `app.yaml`.
