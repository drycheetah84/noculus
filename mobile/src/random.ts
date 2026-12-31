// tweetnacl has no source of random numbers of its own in React Native.
import { getRandomValues } from 'expo-crypto';
import nacl from 'tweetnacl';

nacl.setPRNG((out, n) => {
  const b = new Uint8Array(n);
  getRandomValues(b);
  out.set(b.subarray(0, n));
});
