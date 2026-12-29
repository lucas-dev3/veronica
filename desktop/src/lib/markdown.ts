import MarkdownIt from "markdown-it";

// What agents and tools write is not trusted: the window drives an engine
// with full access to the machine. No HTML, no images (nothing is loaded
// from outside) and only links that open a page.
const md = new MarkdownIt({ html: false, linkify: true, breaks: true }).disable("image");
md.validateLink = (url) => /^(https?|mailto):/i.test(url.trim());

export const render = (text: string): string => md.render(text);

// A card also lists what is to be done. The boxes only show: the text is what
// is kept.
const doc = new MarkdownIt({ html: false, linkify: true, breaks: true }).disable("image");
doc.validateLink = md.validateLink;
doc.core.ruler.after("inline", "tasks", (state) => {
  state.tokens.forEach((token, i) => {
    const first = token.children?.[0];
    if (token.type !== "inline" || state.tokens[i - 2]?.type !== "list_item_open" || first?.type !== "text") return;
    const found = /^\[([ xX])\](\s+|$)/.exec(first.content);
    if (!found) return;
    first.content = first.content.slice(found[0].length);
    const box = new state.Token("html_inline", "", 0);
    box.content = `<input type="checkbox" disabled${found[1] === " " ? "" : " checked"}> `;
    token.children!.unshift(box);
    state.tokens[i - 2].attrJoin("class", "task");
  });
});

export const renderDoc = (text: string): string => doc.render(text);
