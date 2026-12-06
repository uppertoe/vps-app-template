perl -0pi -e 's{^data_class: none$}{data_class: health}m' app.yaml
# The declaration carries the data class, so an author regenerates it.
go run ./cmd/server -declaration > deploy/declaration.json
