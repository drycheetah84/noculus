import * as SecureStore from 'expo-secure-store';

export const load = (key: string) => SecureStore.getItemAsync(key).catch(() => null);
export const save = (key: string, value: string | null) =>
  value === null ? SecureStore.deleteItemAsync(key) : SecureStore.setItemAsync(key, value);
