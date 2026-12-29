/** The version to announce: not the one already put off with "not now". */
export const worthTelling = <T extends { version: string }>(found: T | null, declined: string | null) => (found && found.version !== declined ? found : null);
