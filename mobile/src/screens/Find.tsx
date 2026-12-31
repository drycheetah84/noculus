import { useEffect, useRef, useState } from 'react';
import { Linking, View } from 'react-native';
import { QUEST_3, type Found } from '../headset/discovery';
import { scan, type ScanProblem } from '../transport';
import { Busy, Button, Problem, Row, Screen, T, color } from '../ui';
import type { Known } from './Home';

const PROBLEMS: Record<ScanProblem, string> = {
  off: 'Bluetooth is off. Turn it on to find your headset.',
  denied: 'Noculus isn’t allowed to use Bluetooth. Allow it in the settings of your phone.',
  unsupported: 'This phone has no Bluetooth Low Energy.',
  failed: 'The search didn’t start. Turn Bluetooth off and on, then try again.',
};

/** Lists headsets nearby, or waits for the one that was asked for. */
export function Find(p: { want?: Known; onPick: (f: Found) => void; onBack: () => void }) {
  const [found, setFound] = useState<Found[]>([]);
  const [problem, setProblem] = useState<ScanProblem | null>(null);
  const [run, setRun] = useState(0);
  const pick = useRef(p.onPick);
  pick.current = p.onPick;
  const want = p.want?.serial;

  useEffect(() => {
    setFound([]);
    setProblem(null);
    let picked = false;
    return scan((f) => {
      if (want) {
        if (f.serial === want && !picked) {
          picked = true;
          pick.current(f);
        }
        return;
      }
      setFound((all) => {
        const i = all.findIndex((x) => x.serial === f.serial);
        if (i < 0) return [...all, f];
        const same = all[i].claimed === f.claimed && all[i].name === f.name && all[i].id === f.id;
        return same ? all : all.map((x, j) => (j === i ? f : x));
      });
    }, setProblem);
  }, [want, run]);

  return (
    <Screen title={p.want ? p.want.name : 'Find your headset'} onBack={p.onBack}>
      {!p.want && <T>Turn the headset on and put it next to your phone. Then pick the code that you see in the headset.</T>}
      {problem ? (
        <>
          <Problem>{PROBLEMS[problem]}</Problem>
          {problem === 'denied' && <Button label="Open settings" onPress={() => void Linking.openSettings()} />}
          {problem !== 'unsupported' && <Button quiet label="Try again" onPress={() => setRun(run + 1)} />}
        </>
      ) : (
        <Busy label={p.want ? 'Looking for it. Make sure that it’s on and close by.' : 'Looking for headsets nearby'} />
      )}
      {!p.want && found.length > 0 && (
        <View style={{ borderTopWidth: 1, borderTopColor: color.line, marginHorizontal: -24, paddingHorizontal: 24 }}>
          {found.map((f) => (
            <Row
              key={f.serial}
              title={f.name}
              note={f.claimed ? 'Already set up' : f.model === QUEST_3 ? 'New' : 'New, not a Quest 3'}
              right={
                <T look="head" style={{ letterSpacing: 2, fontVariant: ['tabular-nums'] }}>
                  {f.code}
                </T>
              }
              onPress={() => p.onPick(f)}
            />
          ))}
        </View>
      )}
    </Screen>
  );
}
