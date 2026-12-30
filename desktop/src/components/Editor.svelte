<!-- A file to read and write, with the colors of VS Code. -->
<script lang="ts">
  import { indentWithTab } from "@codemirror/commands";
  import { LanguageDescription } from "@codemirror/language";
  import { languages } from "@codemirror/language-data";
  import { Compartment, EditorState } from "@codemirror/state";
  import { keymap } from "@codemirror/view";
  import { basicSetup, EditorView } from "codemirror";
  import { untrack } from "svelte";
  import { editorTheme } from "../lib/codeTheme.svelte";

  let {
    text,
    file,
    readonly = false,
    change,
    save,
    menu,
  }: {
    text: string;
    file: string;
    readonly?: boolean;
    change: (text: string) => void;
    save: () => void;
    /** A right click, with what is selected. */
    menu?: (at: { x: number; y: number }, chosen?: { from: number; to: number; text: string }) => void;
  } = $props();

  let box: HTMLDivElement;
  let view: EditorView | undefined;
  // Set while the text comes from outside, which is not somebody writing.
  let filling = false;
  const theme = new Compartment();
  const language = new Compartment();
  const locked = new Compartment();

  const dark = () => {
    const chosen = document.documentElement.dataset.theme;
    return chosen === "system" ? matchMedia("(prefers-color-scheme: dark)").matches : chosen !== "light";
  };
  const colors = () => editorTheme(dark());

  function context(event: MouseEvent) {
    if (!menu || !view) return;
    event.preventDefault();
    const { from, to } = view.state.selection.main;
    const doc = view.state.doc;
    // A selection that ends at the start of a line does not take that line.
    const chosen = from === to ? undefined : { from: doc.lineAt(from).number, to: doc.lineAt(to - 1).number, text: view.state.sliceDoc(from, to) };
    menu({ x: event.clientX, y: event.clientY }, chosen);
  }

  $effect(() => {
    const editor = (view = new EditorView({
      parent: box,
      doc: untrack(() => text),
      extensions: [
        basicSetup,
        keymap.of([{ key: "Mod-s", preventDefault: true, run: () => (save(), true) }, indentWithTab]),
        theme.of(untrack(colors)),
        language.of([]),
        locked.of([]),
        EditorView.updateListener.of((update) => update.docChanged && !filling && change(update.state.doc.toString())),
      ],
    }));
    const repaint = () => editor.dispatch({ effects: theme.reconfigure(colors()) });
    const watch = new MutationObserver(repaint);
    watch.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    const system = window.matchMedia?.("(prefers-color-scheme: dark)");
    system?.addEventListener("change", repaint);
    const named = LanguageDescription.matchFilename(languages, file.slice(file.lastIndexOf("/") + 1));
    void named?.load().then((support) => view === editor && editor.dispatch({ effects: language.reconfigure(support) }));
    return () => {
      watch.disconnect();
      system?.removeEventListener("change", repaint);
      editor.destroy();
      view = undefined;
    };
  });

  $effect(() => {
    const said = text;
    if (!view || view.state.doc.toString() === said) return;
    filling = true;
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: said } });
    filling = false;
  });

  $effect(() => {
    const chosen = colors(); // read here, so another choice repaints
    view?.dispatch({ effects: theme.reconfigure(chosen) });
  });

  $effect(() => {
    view?.dispatch({ effects: locked.reconfigure(readonly ? [EditorState.readOnly.of(true), EditorView.editable.of(false)] : []) });
  });
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (the keyboard is the editor's) -->
<div class="editor" bind:this={box} oncontextmenu={context}></div>

<style>
  .editor { height: 100%; min-height: 0; }
  .editor :global(.cm-editor) { height: 100%; font-size: 13px; outline: none; }
  .editor :global(.cm-scroller) { font-family: "Cascadia Code", "Cascadia Mono", Consolas, ui-monospace, var(--emoji), monospace; line-height: 1.5; font-variant-ligatures: none; }
  .editor :global(.cm-gutters) { border-right: 0; }
  .editor :global(.cm-lineNumbers .cm-gutterElement) { min-width: 3ch; padding: 0 4px 0 8px; }
  .editor :global(.cm-foldGutter .cm-gutterElement) { padding: 0 2px; }
</style>
