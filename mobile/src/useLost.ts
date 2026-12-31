import { useEffect, useState } from 'react';
import type { Headset } from './headset/headset';

/** Whether the connection to the headset has ended. */
export function useLost(headset: Headset): boolean {
  const [lost, setLost] = useState(!headset.open);
  useEffect(() => {
    let left = false;
    void headset.closed.then(() => !left && setLost(true));
    return () => {
      left = true;
    };
  }, [headset]);
  return lost;
}
