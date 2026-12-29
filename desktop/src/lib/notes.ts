// What the screen works out about the comments and attachments of a card. The
// limits are the engine's; the one on size is also checked here, not to read and
// send what would be refused.

export const MAX_TEXT = 5000;
export const MAX_FILE = 10 << 20;

/** A size as it is read. */
export function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const kb = Math.round(bytes / 1024);
  if (kb < 1024) return `${kb} KB`;
  return `${(bytes / (1 << 20)).toFixed(1).replace(".", ",")} MB`;
}

const images: Record<string, string> = { png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp" };

/** The type of an image the app draws, by the name; "" for the rest. SVG is one
    of the rest: it can carry a script. */
export function imageType(name: string): string {
  const end = name.slice(name.lastIndexOf(".") + 1).toLowerCase();
  return name.includes(".") && Object.hasOwn(images, end) ? images[end] : "";
}

/** The bytes of a file in base64, as attachment.add takes them. */
export async function fileData(file: Blob): Promise<string> {
  if (file.size > MAX_FILE) throw new Error("o arquivo passa de 10 MB");
  const bytes = new Uint8Array(await file.arrayBuffer());
  let binary = "";
  // In pieces: a call takes only so many arguments.
  for (let at = 0; at < bytes.length; at += 0x8000) binary += String.fromCharCode(...bytes.subarray(at, at + 0x8000));
  return btoa(binary);
}

/** The way back, to draw what attachment.get answers. */
export const dataBytes = (data: string) => Uint8Array.from(atob(data), (c) => c.charCodeAt(0));
