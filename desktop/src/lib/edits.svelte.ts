/** What was written in a file and not saved, kept while its tab is away. */
export interface Draft {
  text: string;
  /** What the file held when the writing began. */
  was: string;
}

export const drafts = $state<Record<string, Draft>>({});

export const draftKey = (path: string, file: string) => `${path}\n${file}`;
