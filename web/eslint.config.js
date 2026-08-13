import js from "@eslint/js";
import eslintConfigPrettier from "eslint-config-prettier";
import pluginVue from "eslint-plugin-vue";
import tseslint from "typescript-eslint";

const browserGlobals = Object.fromEntries(
  [
    "document",
    "window",
    "Event",
    "HTMLElement",
    "HTMLDetailsElement",
    "HTMLScriptElement",
  ].map((name) => [name, "readonly"]),
);

export default tseslint.config(
  { ignores: ["dist", "coverage", "src/api/types.generated.ts"] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  ...pluginVue.configs["flat/recommended"],
  {
    files: ["src/**/*.{ts,vue}", "tests/**/*.ts"],
    languageOptions: {
      globals: browserGlobals,
      parserOptions: {
        parser: tseslint.parser,
      },
    },
  },
  eslintConfigPrettier,
);
