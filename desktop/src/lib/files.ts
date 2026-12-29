// The files that go with a message. The limits are the engine's, which also
// decides what kind of file it takes; they are checked here not to read and
// send what would be refused.
import { fileData, imageType } from "./notes";

const MAX_FILES = 5;
const MAX_TEXT = 100 << 10;
const MAX_IMAGE = 5 << 20;
const MAX_ALL = 10 << 20;
/** The longer side an image goes with. */
export const MAX_SIDE = 2000;

/** The size an image is drawn down to; null when it goes as it is. */
export function fit(width: number, height: number): { width: number; height: number } | null {
  const side = Math.max(width, height);
  if (side <= MAX_SIDE) return null;
  const of = (n: number) => Math.max(1, Math.round((n * MAX_SIDE) / side));
  return { width: of(width), height: of(height) };
}

/** A large image drawn smaller, in its own format. A GIF goes as a PNG of its
    first picture: a canvas writes no GIF. */
export async function shrink(file: File): Promise<File> {
  if (!file.type.startsWith("image/")) return file;
  // One that does not open goes as it is, for the engine to say.
  const image = await createImageBitmap(file).catch(() => null);
  const size = image && fit(image.width, image.height);
  if (!image || !size) return file;
  const canvas = Object.assign(document.createElement("canvas"), size);
  canvas.getContext("2d")!.drawImage(image, 0, 0, size.width, size.height);
  const blob = await new Promise<Blob | null>((done) => canvas.toBlob(done, file.type));
  if (!blob) return file;
  const name = blob.type === file.type ? file.name : file.name.replace(/\.[^.]*$/, ".png");
  return new File([blob], name, { type: blob.type });
}

/** The list with the new files that fit in it, and why the others do not. */
export function add(held: File[], given: File[]): { files: File[]; errors: string[] } {
  const files = [...held];
  const errors: string[] = [];
  for (const file of given) {
    const image = !!imageType(file.name) || file.type.startsWith("image/");
    if (files.length >= MAX_FILES) errors.push(`${file.name}: são até ${MAX_FILES} anexos por mensagem`);
    else if (image && file.size > MAX_IMAGE) errors.push(`${file.name}: a imagem passa de 5 MB`);
    else if (!image && file.size > MAX_TEXT) errors.push(`${file.name}: o arquivo passa de 100 KB`);
    else if (files.reduce((all, f) => all + f.size, file.size) > MAX_ALL) errors.push(`${file.name}: os anexos passam de 10 MB na mensagem`);
    else files.push(file);
  }
  return { files, errors };
}

/** As `send` takes them. */
export const payload = (files: File[]) => Promise.all(files.map(async (f) => ({ name: f.name, data: await fileData(f) })));
