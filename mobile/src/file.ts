import { File } from 'expo-file-system';

/** A file of the phone that is read piece by piece; a long video doesn’t fit into memory. */
export interface Source {
  size: number;
  read: (at: number, length: number) => Promise<Blob | Uint8Array>;
  close: () => void;
}

export async function openFile(uri: string): Promise<Source> {
  const file = new File(uri).open();
  return {
    size: file.size ?? 0,
    read: (at, length) => {
      file.offset = at;
      return file.readBytes(length);
    },
    close: () => file.close(),
  };
}
