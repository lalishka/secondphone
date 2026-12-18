# Recipe template

Copy this folder, rename it after the app (`recipes/<app>/`), and replace the four files.

| File | What goes in it |
|---|---|
| `recipe.js` | The script. Rename it to what it does (`send.js`, `read.js`) |
| `manifest.json` | One entry per script: saved name, arguments, and whether it was verified on a phone |
| `recipe.test.js` | Mock tests. They run with `npm test` |
| `README.md` | What the recipe does, its arguments, its result codes and its limits |

Before you open a pull request, go through the checklist in [the recipes README](../README.md#adding-a-recipe).
