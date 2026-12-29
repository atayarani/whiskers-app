// Asks the companion whether this app can edit. The companion can be busy or still starting, so a
// failed check runs again every five seconds for one minute. Call the result to start again.
export function initEditing({ check, enable, report, later = setTimeout, cancel = clearTimeout }) {
  let enabled = false;
  let failed = false;
  let latest = 0;
  let timer;
  return async function start(tries = 12) {
    if (enabled) return;
    cancel(timer);
    const run = ++latest;
    try {
      await check();
    } catch (error) {
      if (enabled || run !== latest) return;
      // Report only the first and last failure, so that other messages stay readable.
      if (tries <= 1) report(`Editing is not available. Select ↻ to try again. (${error.message})`);
      else if (!failed) report("Editing is not available yet. Whiskers is waiting for the companion…");
      failed = tries > 1;
      if (tries > 1) timer = later(() => void start(tries - 1), 5000);
      return;
    }
    if (enabled) return;
    enabled = true;
    cancel(timer);
    enable();
  };
}
