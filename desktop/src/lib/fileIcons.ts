// The icon of a file in the tree and the tabs, by its name and ending. Drawings
// of material-icon-theme (MIT), put in as SVG: the app loads no data: image.

const drawings = import.meta.glob<string>(
  "/node_modules/material-icon-theme/icons/{python,rust,javascript,typescript,react,react_ts,svelte,vue,html,css,sass,json,markdown,yaml,toml,docker,nodejs,git,tune,console,database,go,java,kotlin,c,cpp,csharp,php,ruby,swift,dart,xml,svg,image,pdf,zip,lock,settings,readme,license,document,test-ts,test-js,nest,eslint,prettier,tsconfig,vite,vitest,makefile,log,table,video,audio,font,key}.svg",
  { query: "?raw", import: "default", eager: true },
);

const NAMES: [RegExp, string][] = [
  [/^(.+\.)?dockerfile$|^docker-compose.*\.ya?ml$|^\.dockerignore$/, "docker"],
  [/^package(-lock)?\.json$|^\.npmrc$|^\.nvmrc$/, "nodejs"],
  [/^tsconfig.*\.json$/, "tsconfig"],
  [/^nest-cli\.json$/, "nest"],
  [/^\.?eslint/, "eslint"],
  [/^\.prettier/, "prettier"],
  [/^vite\.config\./, "vite"],
  [/^vitest\.config\./, "vitest"],
  [/^\.git/, "git"],
  [/^\.env/, "tune"],
  [/^readme/, "readme"],
  [/^licen[sc]e/, "license"],
  [/^makefile$/, "makefile"],
  [/\.(test|spec)\.[cm]?tsx?$/, "test-ts"],
  [/\.(test|spec)\.[cm]?jsx?$/, "test-js"],
];

const ENDINGS: Record<string, string> = {
  py: "python", rs: "rust", js: "javascript", mjs: "javascript", cjs: "javascript", jsx: "react", ts: "typescript", mts: "typescript", cts: "typescript", tsx: "react_ts",
  svelte: "svelte", vue: "vue", html: "html", htm: "html", css: "css", scss: "sass", sass: "sass", json: "json", md: "markdown", mdx: "markdown", yml: "yaml", yaml: "yaml", toml: "toml",
  sh: "console", bash: "console", zsh: "console", fish: "console", ps1: "console", bat: "console", cmd: "console", sql: "database", db: "database", go: "go", java: "java", kt: "kotlin",
  c: "c", h: "c", cpp: "cpp", cc: "cpp", hpp: "cpp", cs: "csharp", php: "php", rb: "ruby", swift: "swift", dart: "dart", xml: "xml", svg: "svg",
  png: "image", jpg: "image", jpeg: "image", gif: "image", webp: "image", ico: "image", pdf: "pdf", zip: "zip", gz: "zip", tar: "zip", rar: "zip", "7z": "zip",
  lock: "lock", ini: "settings", cfg: "settings", conf: "settings", log: "log", csv: "table", tsv: "table", xlsx: "table", mp4: "video", webm: "video", mp3: "audio", wav: "audio", ogg: "audio",
  ttf: "font", otf: "font", woff: "font", woff2: "font", pem: "key", key: "key",
};

export function iconName(path: string): string {
  const file = path.slice(path.lastIndexOf("/") + 1).toLowerCase();
  return NAMES.find(([name]) => name.test(file))?.[1] ?? ENDINGS[file.slice(file.lastIndexOf(".") + 1)] ?? "document";
}

export const fileIcon = (path: string): string => drawings[`/node_modules/material-icon-theme/icons/${iconName(path)}.svg`];
