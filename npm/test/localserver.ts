import type http from 'node:http';

/**
 * Bind a server to a free port and return that port.
 *
 * `server.listen(0)` binds on a later tick, so `server.address()` read straight
 * after it returns null. Reading it that way made every suite that starts a
 * local OmniRoute stub throw "server did not bind" — and because the throw came
 * before the matching close(), the half-started server kept the process alive,
 * so `node --test` never exited and the suite hung instead of failing.
 *
 * The bind is on the default host, as it was before: the stubs are reached
 * through `localhost`, which may resolve to either loopback family.
 */
export async function listenOnFreePort(server: http.Server): Promise<number> {
  await new Promise<void>((resolve, reject) => {
    const onError = (err: Error) => reject(err);
    server.once('error', onError);
    server.listen(0, () => {
      server.off('error', onError);
      resolve();
    });
  });
  const address = server.address();
  if (!address || typeof address === 'string') {
    throw new Error('server did not bind');
  }
  return address.port;
}
