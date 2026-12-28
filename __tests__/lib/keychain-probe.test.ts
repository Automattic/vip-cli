import { afterEach, beforeEach, describe, expect, it, jest } from '@jest/globals';

// Control only the native credential-store boundary; no OS keychain is needed.
const getPassword = jest.fn< ( service: string, account: string ) => Promise< string | null > >();

// In the fallback path, use a fixture instead of opening the user's Configstore file.
jest.mock( 'configstore', () =>
	jest.fn().mockImplementation( () => ( { get: () => 'file-backed fixture' } ) )
);
jest.mock( '../../src/lib/api/http', () => jest.fn() );
jest.mock( '../../src/lib/tracker', () => ( { trackEvent: jest.fn() } ) );

const originalPlatform = Object.getOwnPropertyDescriptor( process, 'platform' );
let previousToken: string | undefined;

function setPlatform( platform: NodeJS.Platform ): void {
	Object.defineProperty( process, 'platform', { value: platform, configurable: true } );
}

beforeEach( () => {
	previousToken = process.env.VIP_CLI_TOKEN;
	delete process.env.VIP_CLI_TOKEN;
	getPassword.mockReset();
	jest.doMock( '@github/keytar', () => ( { getPassword } ) );
} );

afterEach( () => {
	if ( originalPlatform ) {
		Object.defineProperty( process, 'platform', originalPlatform );
	}
	if ( previousToken === undefined ) {
		delete process.env.VIP_CLI_TOKEN;
	} else {
		process.env.VIP_CLI_TOKEN = previousToken;
	}
} );

describe( 'system keychain probe', () => {
	it( 'uses the system keychain when the probe entry is absent', async () => {
		await jest.isolateModulesAsync( async () => {
			getPassword.mockResolvedValueOnce( null ).mockResolvedValueOnce( 'fixture' );
			const { getKeychain } =
				jest.requireActual< typeof import('../../src/lib/keychain') >( '../../src/lib/keychain' );

			const keychain = await getKeychain();

			await expect( keychain.getPassword( 'test-entry' ) ).resolves.toBe( 'fixture' );
		} );
	} );

	it( 'uses file-backed storage on Linux when the native probe rejects', async () => {
		setPlatform( 'linux' );
		await jest.isolateModulesAsync( async () => {
			getPassword.mockRejectedValueOnce( new Error( 'No D-Bus session bus' ) );
			const { getKeychain } =
				jest.requireActual< typeof import('../../src/lib/keychain') >( '../../src/lib/keychain' );

			const keychain = await getKeychain();

			await expect( keychain.getPassword( 'test-entry' ) ).resolves.toBe( 'file-backed fixture' );
		} );
	} );

	it( 'reports a rejected probe as a read failure and retries on the next read', async () => {
		setPlatform( 'darwin' );
		await jest.isolateModulesAsync( async () => {
			const cause = new Error( 'Keychain interaction not allowed' );
			getPassword
				.mockRejectedValueOnce( cause )
				.mockResolvedValueOnce( null )
				.mockResolvedValueOnce( 'fixture' );
			const { getKeychain } =
				jest.requireActual< typeof import('../../src/lib/keychain') >( '../../src/lib/keychain' );
			const { default: Token, KeychainError } =
				jest.requireActual< typeof import('../../src/lib/token') >( '../../src/lib/token' );

			const error = await Token.get().catch( ( err: unknown ) => err );

			expect( error ).toBeInstanceOf( KeychainError );
			expect( error ).toMatchObject( {
				cause,
				message: expect.stringContaining( 'Unable to read VIP-CLI credentials' ),
			} );
			const keychain = await getKeychain();
			await expect( keychain.getPassword( 'test-entry' ) ).resolves.toBe( 'fixture' );
		} );
	} );

	it( 'uses file-backed storage when the native keychain module cannot load', async () => {
		jest.doMock( '@github/keytar', () => {
			throw new Error( 'Native addon unavailable' );
		} );
		await jest.isolateModulesAsync( async () => {
			const { getKeychain } =
				jest.requireActual< typeof import('../../src/lib/keychain') >( '../../src/lib/keychain' );
			const keychain = await getKeychain();

			await expect( keychain.getPassword( 'test-entry' ) ).resolves.toBe( 'file-backed fixture' );
		} );
	} );

	it( 'gives direct callers actionable guidance when the keychain probe fails', async () => {
		setPlatform( 'darwin' );
		await jest.isolateModulesAsync( async () => {
			const cause = new Error( 'Keychain interaction not allowed' );
			getPassword.mockRejectedValueOnce( cause );
			const { default: Token } =
				jest.requireActual< typeof import('../../src/lib/token') >( '../../src/lib/token' );
			const { default: UserError } = jest.requireActual<
				typeof import('../../src/lib/user-error')
			>( '../../src/lib/user-error' );

			const error = await Token.uuid().catch( ( err: unknown ) => err );

			expect( error ).toBeInstanceOf( UserError );
			expect( error ).toMatchObject( {
				cause,
				message: expect.stringContaining( 'Retry from a session with keychain access' ),
			} );
		} );
	} );

	it( 'reports a revocation failure without deleting credentials when the probe fails during logout', async () => {
		setPlatform( 'darwin' );
		await jest.isolateModulesAsync( async () => {
			const cause = new Error( 'Keychain interaction not allowed' );
			getPassword.mockRejectedValueOnce( cause );
			const { default: logout } =
				jest.requireActual< typeof import('../../src/lib/logout') >( '../../src/lib/logout' );
			const { KeychainError } =
				jest.requireActual< typeof import('../../src/lib/token') >( '../../src/lib/token' );
			const http =
				jest.requireMock< ( typeof import('../../src/lib/api/http') )[ 'default' ] >(
					'../../src/lib/api/http'
				);
			const Configstore =
				jest.requireMock< ( typeof import('configstore') )[ 'default' ] >( 'configstore' );

			const error = await logout().catch( ( err: unknown ) => err );

			expect( error ).toBeInstanceOf( KeychainError );
			expect( error ).toMatchObject( {
				cause,
				message: expect.stringContaining( 'The stored token was kept' ),
			} );
			expect( http ).not.toHaveBeenCalled();
			expect( Configstore ).not.toHaveBeenCalled();
		} );
	} );
} );
