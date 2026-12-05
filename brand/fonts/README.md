Unbounded (headings) and Atkinson Hyperlegible Next (body text), Latin
subset, variable weight, from Fontsource 5.3.0. Both are under the SIL Open
Font License; the licences are beside them. To use other fonts, put the
.woff2 files here and change the @font-face rules in brand/css.go. The CSP
allows fonts only from the app itself, so a font from another site will not
load.

When brand.yaml names a pack, make generate copies the pack's heading font
and its licence into pack/ here, from the pack's own fonts/ folder or from
vps-site-brands. Never edit pack/ by hand: make generate
rewrites it.
