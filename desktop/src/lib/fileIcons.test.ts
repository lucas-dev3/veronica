import { describe, expect, it } from "vitest";
import { fileIcon, iconName } from "./fileIcons";

describe("the icon of a file", () => {
  it.each([
    ["app/main.py", "python"],
    ["src/lib.rs", "rust"],
    ["a/b.component.TS", "typescript"],
    ["x.test.ts", "test-ts"],
    ["view.tsx", "react_ts"],
    ["App.svelte", "svelte"],
    ["deploy/Dockerfile", "docker"],
    ["docker-compose.yml", "docker"],
    ["package.json", "nodejs"],
    ["tsconfig.build.json", "tsconfig"],
    [".env.example", "tune"],
    [".gitignore", "git"],
    ["README.md", "readme"],
    ["dados.json", "json"],
    ["sem-nada", "document"],
    ["x.desconhecido", "document"],
  ])("%s is %s", (path, name) => expect(iconName(path)).toBe(name));

  it("is a drawing for every kind it names", () => {
    for (const path of ["a.py", "a.rs", "Dockerfile", "sem-nada", "a.go", "a.java", "a.lock", "a.svg", "eslint.config.mjs", "vite.config.ts", "a.spec.js"]) {
      expect(fileIcon(path)).toMatch(/^<svg[\s>]/);
    }
  });
});
