// Builds ../internal/web/static/editor.js; the result is committed.
import { build } from "esbuild";

await build({
  entryPoints: ["src/editor.js"],
  outfile: "../internal/web/static/editor.js",
  bundle: true,
  format: "esm",
  minify: true,
  legalComments: "none",
  target: "es2022",
});
