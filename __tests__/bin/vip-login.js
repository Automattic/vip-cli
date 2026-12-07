import { prompt } from 'enquirer';

import command from '../../src/lib/cli/command';
import { trackEvent } from '../../src/lib/tracker';

jest.mock( 'enquirer', () => ( { prompt: jest.fn( async () => ( { continue: false } ) ) } ) );
jest.mock( '../../src/lib/keychain', () => ( {
	getKeychain: async () => ( {
		getPassword: async () => 'eyJhbGciOiJIUzI1NiJ9.eyJpZCI6NywiaWF0IjoxNTE2MjM5MDIyfQ.signature',
	} ),
} ) );
jest.mock( '../../src/lib/tracker', () => ( { trackEvent: jest.fn( async () => [] ) } ) );
jest.mock( 'open', () => ( {
	__esModule: true,
	default: async () => {
		throw new Error( 'private path' );
	},
} ) );
jest.mock( '../../src/lib/cli/command', () => {
	const runner = { command: () => runner, argv: jest.fn( async () => {} ) };
	return {
		__esModule: true,
		default: jest.fn( () => runner ),
		containsAppEnvArgument: () => false,
	};
} );

describe( 'root login routing with a valid stored PAT', () => {
	const originalArgv = process.argv;
	const originalToken = process.env.VIP_CLI_TOKEN;

	beforeEach( () => {
		delete process.env.VIP_CLI_TOKEN;
		jest.clearAllMocks();
		jest.spyOn( console, 'log' ).mockImplementation( () => {} );
	} );

	afterEach( () => {
		process.argv = originalArgv;
		if ( originalToken === undefined ) {
			delete process.env.VIP_CLI_TOKEN;
		} else {
			process.env.VIP_CLI_TOKEN = originalToken;
		}
		jest.restoreAllMocks();
	} );

	it( 'reports a failed browser launch and still accepts manual input', async () => {
		process.argv = [ process.execPath, 'vip', 'login' ];
		prompt
			.mockResolvedValueOnce( { continue: true } )
			.mockResolvedValueOnce( { token: 'malformed' } );
		jest.isolateModules( () => require( '../../src/bin/vip' ) );
		await new Promise( resolve => setImmediate( resolve ) );
		expect( trackEvent.mock.calls.map( ( [ name ] ) => name ) ).toEqual( [
			'login_command_execute',
			'login_command_browser_error',
			'login_command_token_submit_error',
		] );
		expect( JSON.stringify( trackEvent.mock.calls ) ).not.toContain( 'private path' );
	} );

	it( 'starts explicit login even when the stored token is still valid', async () => {
		process.argv = [ process.execPath, 'vip', 'login' ];
		jest.isolateModules( () => require( '../../src/bin/vip' ) );
		await new Promise( resolve => setImmediate( resolve ) );

		expect( prompt ).toHaveBeenCalledWith( expect.objectContaining( { name: 'continue' } ) );
		expect( command ).not.toHaveBeenCalled();
	} );
} );
