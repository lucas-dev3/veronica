// The block of steps of a turn: open while the agent works on it, closed in
// its summary after, unless the person chose otherwise.

/** Whether the block is open: the setting, or the turn under way that the person did not close. */
export const traceOpen = (live: boolean, openSteps: boolean, closedByHand: boolean) => openSteps || (live && !closedByHand);

/** The index of the last block of steps: the turn under way when the agent works. */
export function lastTools(blocks: { kind: string }[]): number {
  for (let i = blocks.length - 1; i >= 0; i--) if (blocks[i].kind === "tools") return i;
  return -1;
}
