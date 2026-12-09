import { prompt } from 'enquirer';

import API from '../../src/lib/api';
import command from '../../src/lib/cli/command';
import { aliasUser, trackEvent } from '../../src/lib/tracker';

jest.mock( '../../src/lib/api', () => jest.fn() );
jest.mock( '../../src/lib/rechallenge/token-cache', () => ( { clearAll: jest.fn() } ) );
jest.mock( 'enquirer', () => ( { prompt: jest.fn( async () => ( { continue: false } ) ) } ) );
jest.mock( '../../src/lib/keychain', () => ( {
	getKeychain: async () => ( {
		setPassword: async () => true,
		getPassword: async () => 'eyJhbGciOiJIUzI1NiJ9.eyJpZCI6NywiaWF0IjoxNTE2MjM5MDIyfQ.signature',
	} ),
} ) );
jest.mock( '../../src/lib/tracker', () => ( {
	trackEvent: jest.fn( async () => [] ),
	aliasUser: jest.fn(),
} ) );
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

	it( 'refreshes the cached staff lookup before aliasing the saved account', async () => {
		const jwt = 'eyJhbGciOiJIUzI1NiJ9.eyJpZCI6OCwiaWF0IjoxNTE2MjM5MDIyfQ.signature';
		process.argv = [ process.execPath, 'vip', 'login' ];
		jest.spyOn( process, 'exit' ).mockImplementation( () => {} );
		prompt.mockResolvedValueOnce( { continue: true } ).mockResolvedValueOnce( { token: jwt } );
		API.mockReturnValueOnce( {
			query: async () => ( { data: { me: { isVIP: false } } } ),
		} ).mockReturnValueOnce( { query: async () => ( { data: { me: { isVIP: true } } } ) } );
		let aliasStaff;
		await jest.isolateModulesAsync( async () => {
			const flags = require( '../../src/lib/api/feature-flags' );
			expect( ( await flags.get() ).data.me.isVIP ).toBe( false );
			aliasUser.mockImplementationOnce( async () => {
				aliasStaff = ( await flags.get() ).data.me.isVIP;
			} );
			require( '../../src/bin/vip' );
			await new Promise( resolve => setImmediate( resolve ) );
		} );
		expect( aliasUser ).toHaveBeenCalledWith( 8 );
		expect( aliasStaff ).toBe( true );
		expect( API ).toHaveBeenCalledTimes( 2 );
	} );

	it( 'starts explicit login even when the stored token is still valid', async () => {
		process.argv = [ process.execPath, 'vip', 'login' ];
		jest.isolateModules( () => require( '../../src/bin/vip' ) );
		await new Promise( resolve => setImmediate( resolve ) );

		expect( prompt ).toHaveBeenCalledWith( expect.objectContaining( { name: 'continue' } ) );
		expect( command ).not.toHaveBeenCalled();
	} );
} );
