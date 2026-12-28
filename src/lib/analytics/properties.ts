import env from '../env';

// The executing CLI owns these fields, including for direct Tracks calls.
export const cliProperties = {
	cli_version: env.app.version,
	cli_runtime: 'node',
	cli_runtime_version: process.versions.node,
} as const;
