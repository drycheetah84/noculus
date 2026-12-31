// What every page of the app uses: the server, and the way to other pages.
import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { AppState } from 'react-native';
import { explain } from './explain';
import type { Session } from './screens/SignIn';
import type { Server } from './server';
import type { Photo } from './types';

export type Tab = 'store' | 'headsets' | 'chats' | 'photos' | 'you';

export type Page =
  | { at: 'app'; id: string }
  | { at: 'review'; id: string }
  | { at: 'library' }
  | { at: 'headset'; id: string }
  | { at: 'code'; code?: string }
  | { at: 'chat'; id: string }
  | { at: 'write' }
  | { at: 'people' }
  | { at: 'person'; name: string }
  | { at: 'photo'; photo: Photo }
  | { at: 'news' }
  | { at: 'profile' }
  | { at: 'privacy' };

export interface App {
  server: Server;
  session: Session;
  open: (page: Page) => void;
  back: () => void;
  go: (tab: Tab, page?: Page) => void;
  say: (text: string) => void;
  signOut: () => void;
  /** Asks again what is new, for the dots on the tabs. */
  hear: () => void;
}
export const AppContext = createContext<App | null>(null);
export const useApp = () => useContext(AppContext)!;

/** Whether a page is on the screen; pages below it stay as they were left. */
export const ShownContext = createContext(true);

/** Loads a page's data, and again every so many milliseconds while it is shown. */
export function useLoad<T>(path: string, every = 0) {
  const { server } = useApp();
  const shown = useContext(ShownContext);
  const [data, setData] = useState<T | undefined>(() => server.seen.get(path));
  const [problem, setProblem] = useState('');
  const now = useRef(path);
  now.current = path;

  const reload = useCallback(async () => {
    try {
      const d = await server.get<T>(path);
      server.seen.set(path, d);
      if (now.current !== path) return;
      setData(d);
      setProblem('');
    } catch (e) {
      if (now.current === path) setProblem(explain(e));
    }
  }, [server, path]);

  useEffect(() => {
    if (!shown) return;
    setData(server.seen.get(path));
    setProblem('');
    void reload();
    if (!every) return;
    const timer = setInterval(() => AppState.currentState !== 'background' && void reload(), every);
    return () => clearInterval(timer);
  }, [server, path, every, reload, shown]);

  return { data, problem, reload };
}

/** Runs something that a button starts, and says what went wrong. */
export function useAct() {
  const { say } = useApp();
  const [busy, setBusy] = useState('');
  const act = useCallback(
    async (name: string, work: () => Promise<unknown>) => {
      setBusy(name);
      try {
        await work();
      } catch (e) {
        say(explain(e));
      }
      setBusy('');
    },
    [say],
  );
  return { busy, act };
}
