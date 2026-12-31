import type { Source } from './file';

export async function openFile(uri: string): Promise<Source> {
  const blob = await (await fetch(uri)).blob();
  return { size: blob.size, read: async (at, length) => blob.slice(at, at + length), close: () => {} };
}
