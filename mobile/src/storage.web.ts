// The browser version is only a preview of the app; it forgets with the tab.
export const load = async (key: string) => sessionStorage.getItem(key);
export const save = async (key: string, value: string | null) =>
  value === null ? sessionStorage.removeItem(key) : sessionStorage.setItem(key, value);
