import { afterEach, beforeEach, expect, jest, test } from '@jest/globals';

import command from '../../src/lib/cli/command';
import {
	destroyEnvironment,
	exec,
	stopEnvironment,
} from '../../src/lib/dev-environment/dev-environment-core';
import { trackEvent } from '../../src/lib/tracker';

import '../../src/bin/vip-dev-env-stop';
import '../../src/bin/vip-dev-env-exec';
import '../../src/bin/vip-dev-env-purge';
import '../../src/bin/vip-dev-env-envvar-get';
import '../../src/bin/vip-dev-env-envvar-delete';

jest.mock( '../../src/lib/cli/command', () => {
	const handlers = {};
	const factory = ( { usage } ) => {
		const runner = {
			option: () => runner,
			examples: () => runner,
			argv: ( _argv, fn ) => {
				handlers[ usage ] = fn;
			},
		};
		return runner;
	};
	factory.handlers = handlers;
	return factory;
} );
jest.mock( '../../src/lib/dev-environment/dev-environment-cli', () => ( {
	getEnvironmentName: async () => 'example',
	getEnvTrackingInfo: slug => ( { slug } ),
	handleCLIException: jest.fn(),
	getDevEnvLogFile: jest.fn(),
	validateDependencies: jest.fn(),
} ) );
jest.mock( '../../src/lib/dev-environment/dev-environment-core', () => ( {
	getAllEnvironmentNames: () => [ 'example', 'example2' ],
	destroyEnvironment: jest.fn(),
	exec: jest.fn(),
	stopEnvironment: jest.fn(),
} ) );
jest.mock( '../../src/lib/dev-environment/env-vars', () => ( { readEnvFile: async () => [] } ) );
jest.mock( '../../src/lib/dev-environment/dev-environment-lando', () => ( {
	bootstrapLando: jest.fn(),
} ) );
jest.mock( '../../src/lib/tracker', () => ( { trackEvent: jest.fn() } ) );

const originalExitCode = process.exitCode;

beforeEach( () => {
	jest.clearAllMocks();
	jest.spyOn( console, 'log' ).mockImplementation( () => {} );
	jest.spyOn( console, 'error' ).mockImplementation( () => {} );
	jest.spyOn( process.stderr, 'write' ).mockReturnValue( true );
	process.exitCode = undefined;
} );

afterEach( () => {
	jest.restoreAllMocks();
	process.exitCode = originalExitCode;
} );

test( 'stop tracks success with an unset exit code', async () => {
	await command.handlers[ 'vip dev-env stop' ]( [], {} );
	expect( trackEvent.mock.calls.map( ( [ name ] ) => name ) ).toEqual( [
		'dev_env_stop_command_execute',
		'dev_env_stop_command_success',
	] );
} );

test.each( [ 'stop', 'purge' ] )( '%s reports one failure across environments', async action => {
	const run = action === 'stop' ? stopEnvironment : destroyEnvironment;
	run.mockRejectedValue( new Error( 'failed' ) );
	await command.handlers[ 'vip dev-env ' + action ]( [], { force: true, all: true } );
	expect( run ).toHaveBeenCalledTimes( 2 );
	expect( process.exitCode ).toBe( 1 );
	expect( trackEvent.mock.calls.map( ( [ name ] ) => name ) ).toEqual( [
		`dev_env_${ action }_command_execute`,
		`dev_env_${ action }_command_error`,
	] );
} );

test.each( [ 'get', 'delete' ] )(
	'envvar %s records a missing variable as an error',
	async action => {
		await command.handlers[ 'vip dev-env envvar ' + action ]( [ 'EXAMPLE' ], {} );
		expect( process.exitCode ).toBe( 1 );
		expect( trackEvent.mock.calls.map( ( [ name ] ) => name ) ).toEqual( [
			`dev_env_envvar_${ action }_command_execute`,
			`dev_env_envvar_${ action }_command_error`,
		] );
	}
);

test( 'exec does not report success after a nonzero exit', async () => {
	exec.mockRejectedValueOnce( new Error( 'private command arguments' ) );
	await command.handlers[ 'vip dev-env exec' ]( [], { force: true } );
	expect( process.exitCode ).toBe( 1 );
	expect( trackEvent.mock.calls ).toEqual( [
		[ 'dev_env_exec_command_execute', { slug: 'example' } ],
		[ 'dev_env_exec_command_error', { slug: 'example', failure: 'Command failed' } ],
	] );
} );
