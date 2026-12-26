/** Where the local daemon listens. The desktop shell gives every page the daemon's port before it loads (see lib.rs), and a page outside the shell uses the usual one. */
export const DAEMON_HOST_PORT = `127.0.0.1:${(globalThis as { JUNE_PORT?: number }).JUNE_PORT ?? 6942}`;
