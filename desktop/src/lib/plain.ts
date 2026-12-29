// Text of a skill that someone else wrote, before the person is shown it to
// decide: nothing in it may hide, break a line or turn the reading around.

/** Controls, format marks, line breaks and everything that draws nothing. */
const unseen = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\u2800]/gu;

const pictured = /\p{Extended_Pictographic}[\uFE0F\p{Emoji_Modifier}]?$/u;

/** What an emoji is made of stays: the joiner between two, the choice of its drawing. */
function ofEmoji(char: string, text: string, at: number) {
  const before = text.slice(Math.max(0, at - 4), at);
  const after = text.slice(at + 1, at + 3);
  if (char === "\u200D") return pictured.test(before) && /^\p{Extended_Pictographic}/u.test(after);
  if (char !== "\uFE0F") return false;
  return /\p{Extended_Pictographic}$/u.test(before) || after.startsWith("\u20E3");
}

const written = (text: string) =>
  text.replace(unseen, (c, at: number) => (ofEmoji(c, text, at) ? c : `⟨U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, "0")}⟩`));

/** A name or an address: each such character is written by its number, and a
 * long run of spaces, which would push the rest out of sight, by its length. */
export const plain = (text: string) => written(text).replace(/\p{Zs}{3,}/gu, (run) => `⟨${run.length} espaços⟩`);

/** A line of a document: its spaces are part of it and stay. */
export const plainKept = (line: string) => written(line);

/** A description, in one line: its own line breaks and indents are only spaces. */
export const plainLine = (text: string) => written(text.trim().replace(/[ \t]*[\r\n]+[ \t]*/g, " ").replace(/\p{Zs}{2,}/gu, " "));
