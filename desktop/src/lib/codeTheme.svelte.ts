// The colors of code, in the editor and in the diffs. "vscode" follows the
// app's light or dark; the others are what they are.
import { oneDark } from "@codemirror/theme-one-dark";
import type { Extension } from "@codemirror/state";
import { dracula } from "@uiw/codemirror-theme-dracula";
import { githubDark, githubLight } from "@uiw/codemirror-theme-github";
import { monokai } from "@uiw/codemirror-theme-monokai";
import { nord } from "@uiw/codemirror-theme-nord";
import { tokyoNight } from "@uiw/codemirror-theme-tokyo-night";
import { vscodeDark, vscodeLight } from "@uiw/codemirror-theme-vscode";

/** Background, text, then comment, keyword, string, number, function, type,
 * property and meta: what the diffs are painted with. */
type Palette = [string, string, string, string, string, string, string, string, string, string];
const NAMES = ["bg", "fg", "comment", "keyword", "string", "number", "title", "type", "attr", "meta"];

export const THEMES: { id: string; label: string; editor?: Extension; colors?: Palette }[] = [
  { id: "vscode", label: "VS Code" },
  { id: "dracula", label: "Dracula", editor: dracula, colors: ["#282a36", "#f8f8f2", "#6272a4", "#ff79c6", "#f1fa8c", "#bd93f9", "#50fa7b", "#8be9fd", "#66d9ef", "#ffb86c"] },
  { id: "one-dark", label: "One Dark", editor: oneDark, colors: ["#282c34", "#abb2bf", "#7d8799", "#c678dd", "#98c379", "#d19a66", "#61afef", "#e5c07b", "#e06c75", "#56b6c2"] },
  { id: "tokyo-night", label: "Tokyo Night", editor: tokyoNight, colors: ["#1a1b26", "#a9b1d6", "#565f89", "#bb9af7", "#9ece6a", "#ff9e64", "#7aa2f7", "#2ac3de", "#7dcfff", "#e0af68"] },
  { id: "github-dark", label: "GitHub escuro", editor: githubDark, colors: ["#0d1117", "#c9d1d9", "#8b949e", "#ff7b72", "#a5d6ff", "#79c0ff", "#d2a8ff", "#ffa657", "#79c0ff", "#ff7b72"] },
  { id: "github-light", label: "GitHub claro", editor: githubLight, colors: ["#ffffff", "#24292e", "#6a737d", "#d73a49", "#032f62", "#005cc5", "#6f42c1", "#e36209", "#005cc5", "#d73a49"] },
  { id: "monokai", label: "Monokai", editor: monokai, colors: ["#272822", "#f8f8f2", "#75715e", "#f92672", "#e6db74", "#ae81ff", "#a6e22e", "#66d9ef", "#a6e22e", "#fd971f"] },
  { id: "nord", label: "Nord", editor: nord, colors: ["#2e3440", "#d8dee9", "#4c566a", "#81a1c1", "#a3be8c", "#b48ead", "#88c0d0", "#8fbcbb", "#8fbcbb", "#d08770"] },
];

export const codeTheme = $state({ name: localStorage.getItem("code.theme") ?? "vscode" });

export function chooseTheme(name: string) {
  codeTheme.name = name;
  localStorage.setItem("code.theme", name);
}

const chosen = () => THEMES.find((t) => t.id === codeTheme.name) ?? THEMES[0];

/** The editor's theme; `dark` is the app's, for the one that follows it. */
export const editorTheme = (dark: boolean): Extension => chosen().editor ?? (dark ? vscodeDark : vscodeLight);

/** The variables a diff is painted with; none for VS Code, which app.css has. */
export const themeStyle = () => chosen().colors?.map((color, i) => `--code-${NAMES[i]}: ${color}`).join("; ") ?? "";
