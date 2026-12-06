When brand.yaml names a pack, make pack copies it here from the release of
the module that brand.yaml names, with its fonts/ folder if it has one, and
with SOURCE recording where it came from and each file's checksum. The app's builds read only this copy, so they
need no access to the pack's own repository. Never edit these files by
hand: change brand.yaml and run make pack, then make generate.
