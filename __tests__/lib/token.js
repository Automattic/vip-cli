jest.mock( '../../src/lib/keychain', () => {
	const store = new Map();
	return {
		getKeychain: jest.fn( async () => ( {
			getPassword: async key => store.get( key ) ?? null,
			setPassword: async ( key, value ) => {
				store.set( key, value );
				return true;
			},
			deletePassword: async key => store.delete( key ),
		} ) ),
	};
} );

jest.resetModules();
const { getKeychain } = require( '../../src/lib/keychain' );
const { default: Token, KeychainError, SERVICE } = require( '../../src/lib/token' );
const { default: UserError } = require( '../../src/lib/user-error' );

function tokenWithClaims( claims ) {
	return `eyJhbGciOiJub25lIn0.${ Buffer.from( JSON.stringify( claims ) ).toString(
		'base64url'
	) }.`;
}

describe( 'token tests', () => {
	it( 'should correctly validate token', () => {
		// Does not expire
		const rawToken =
			'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwiaWQiOjcsImlhdCI6MTUxNjIzOTAyMn0.RTJMXHhhiaCxQberZ5Pre7SBU3Ci8EvCyaOXoqG3pNA';
		const token = new Token( rawToken );
		expect( token.valid() ).toEqual( true );
		expect( token.expired() ).toEqual( false );
	} );

	it( 'should correctly validate token missing an id', () => {
		const rawToken =
			'eyJ0eXAiOiJKV1QiLCJhbGciOiJIUzI1NiJ9.eyJpc3MiOiJPbmxpbmUgSldUIEJ1aWxkZXIiLCJpYXQiOjE1MTYxMzUyNzYsImV4cCI6MjUyNDYwODAwMCwiYXVkIjoiIiwic3ViIjoiIn0.seD8rBKJS0usjYApigqizitlNcmzcrYlGt9DyCm3I4c';
		const token = new Token( rawToken );
		expect( token.valid() ).toEqual( false );
	} );

	it( 'should error for invalid token', () => {
		const rawToken =
			'eyJ0eXAiOiJKV1QiLCJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwibmFtZSI6IkpvaG4gRG9lIiwiYWRtaW4iOnRydWUsImp0aSI6IjRhM2RmYjE5LTBhMWQtNDE3YS05ODM2LTdjZWIwZTBkM2Q4NSIsImlhdCI6MTUxNjEyMzU1NywiZXhwIjoxNTE2MTI3zM4fQ.atx1YhxB6SQoW99aL97tXNlyJlXWEPZ3Cf1zyfxizvs';
		let token;
		expect( () => {
			token = new Token( rawToken );
		} ).toThrow();
		expect( token ).toBeUndefined();
	} );

	it( 'should not validate expired token', () => {
		const rawToken =
			'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJpZCI6MiwiaWF0IjoxNTE1NzExMDY5LCJleHAiOjE1MTU3OTc0Njl9.hZ-mAeoFAahak9WXqAVTOKEU7R_f1VsZfS5HqZOm-a4';
		const token = new Token( rawToken );
		expect( token.valid() ).toEqual( false );
		expect( token.expired() ).toEqual( true );
	} );

	it( 'should correctly validate token with invalid whitespace', () => {
		const leadingWhitespace =
			' eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwiaWQiOjcsImlhdCI6MTUxNjIzOTAyMn0.RTJMXHhhiaCxQberZ5Pre7SBU3Ci8EvCyaOXoqG3pNA';
		let token = new Token( leadingWhitespace );
		expect( token.valid() ).toEqual( true );

		const trailingWhitespace =
			'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwiaWQiOjcsImlhdCI6MTUxNjIzOTAyMn0.RTJMXHhhiaCxQberZ5Pre7SBU3Ci8EvCyaOXoqG3pNA ';
		token = new Token( trailingWhitespace );
		expect( token.valid() ).toEqual( true );

		const justWhitespace = ' ';
		token = new Token( justWhitespace );
		expect( token.valid() ).toEqual( false );
	} );

	it( 'should consistently return uuid', () => {
		return Token.uuid().then( uuid1 => {
			return Token.uuid().then( uuid2 => {
				expect( uuid1 ).toBe( uuid2 );
			} );
		} );
	} );

	it( 'preserves unrelated fake credentials across token operations and failures', async () => {
		const keychain = await getKeychain();
		await keychain.setPassword( 'unrelated', 'sentinel' );
		await Token.set( 'test-token' );
		await expect( Token.get() ).rejects.toThrow();
		await Token.purge();
		expect( await keychain.getPassword( 'unrelated' ) ).toBe( 'sentinel' );
	} );

	describe( 'getServiceName()', () => {
		// TODO how do we test this when it comes from env var, which we've already overridden?
		it.todo( 'should return default service name for default API_HOST' );

		it( 'should add the API_HOST to the service name if overridden', () => {
			const name = Token.getServiceName();

			const sanitizedHost = 'http---localhost-4000'; // Sanitized version of process.env.API_HOST

			expect( name ).toBe( `${ SERVICE }:${ sanitizedHost }` );
		} );

		it( 'should append an optional modifier to the final service name', () => {
			const modifier = '-foo';

			const name = Token.getServiceName( modifier );

			const sanitizedHost = 'http---localhost-4000'; // Sanitized version of process.env.API_HOST

			expect( name ).toBe( `${ SERVICE }:${ sanitizedHost }${ modifier }` );
		} );
	} );
} );

// Credential source selection must never touch a stored credential when an
// environment PAT was explicitly supplied.
describe( 'environment PAT resolution', () => {
	const original = process.env.VIP_CLI_TOKEN;
	const valid =
		'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwiaWQiOjcsImlhdCI6MTUxNjIzOTAyMn0.RTJMXHhhiaCxQberZ5Pre7SBU3Ci8EvCyaOXoqG3pNA';
	let keychainSpy;

	beforeEach( () => {
		getKeychain.mockClear();
		delete process.env.VIP_CLI_TOKEN;
		keychainSpy = jest
			.spyOn( require( '../../src/lib/keychain' ), 'getKeychain' )
			.mockResolvedValue( {
				getPassword: jest.fn().mockResolvedValue( valid ),
				setPassword: jest.fn().mockResolvedValue( true ),
				deletePassword: jest.fn().mockResolvedValue( true ),
			} );
	} );

	afterEach( () => {
		keychainSpy.mockRestore();
		if ( original === undefined ) {
			delete process.env.VIP_CLI_TOKEN;
		} else {
			process.env.VIP_CLI_TOKEN = original;
		}
	} );

	it( 'uses the trimmed environment PAT without reading the keychain', async () => {
		process.env.VIP_CLI_TOKEN = `  ${ valid }  `;
		const resolved = await Token.resolve();
		expect( resolved.source ).toBe( 'environment' );
		expect( resolved.token.raw ).toBe( valid );
		expect( keychainSpy ).not.toHaveBeenCalled();
	} );

	it( 'uses a process-local analytics ID without keychain access for an environment PAT', async () => {
		process.env.VIP_CLI_TOKEN = valid;
		const first = await Token.uuid();
		const second = await Token.uuid();
		expect( first ).toBeTruthy();
		expect( second ).toBe( first );
		expect( keychainSpy ).not.toHaveBeenCalled();
	} );

	it( 'uses the stored PAT when the environment value is blank', async () => {
		process.env.VIP_CLI_TOKEN = '   ';
		const resolved = await Token.resolve();
		expect( resolved.source ).toBe( 'stored' );
		expect( resolved.token.raw ).toBe( valid );
		expect( keychainSpy ).toHaveBeenCalledTimes( 1 );
	} );

	it.each( [
		[ 'malformed', 'not-a-jwt' ],
		[
			'expired',
			'eyJhbGciOiJIUzI1NiJ9.eyJpZCI6MiwiaWF0IjoxNTE1NzExMDY5LCJleHAiOjE1MTU3OTc0Njl9.signature',
		],
		[ 'missing id', 'eyJhbGciOiJIUzI1NiJ9.eyJpYXQiOjE1MTYyMzkwMjJ9.signature' ],
	] )( 'rejects a %s environment PAT without falling back', async ( _label, raw ) => {
		process.env.VIP_CLI_TOKEN = raw;
		await expect( Token.resolve() ).rejects.toThrow( /VIP_CLI_TOKEN/ );
		expect( keychainSpy ).not.toHaveBeenCalled();
	} );

	it.each( [
		[ 'null issue time', { iat: null } ],
		[ 'boolean issue time', { iat: true } ],
		[ 'string issue time', { iat: 'bad' } ],
		[ 'numeric string issue time', { iat: '1516239022' } ],
		[ 'zero issue time', { iat: 0 } ],
		[ 'negative issue time', { iat: -1 } ],
		[ 'out-of-range issue time', { iat: 8.64e12 + 1 } ],
		[ 'string identity', { id: '7' } ],
		[ 'object identity', { id: {} } ],
		[ 'boolean identity', { id: true } ],
		[ 'fractional identity', { id: 0.5 } ],
		[ 'negative identity', { id: -7 } ],
		[ 'unsafe identity', { id: Number.MAX_SAFE_INTEGER + 1 } ],
		[ 'zero expiry', { exp: 0 } ],
		[ 'year-one expiry', { exp: -62135596800 } ],
		[ 'null expiry', { exp: null } ],
		[ 'boolean expiry', { exp: false } ],
		[ 'string expiry', { exp: '2524608000' } ],
		[ 'out-of-range expiry', { exp: 8.64e12 + 1 } ],
	] )( 'rejects %s without reading stored credentials', async ( _label, changes ) => {
		process.env.VIP_CLI_TOKEN = tokenWithClaims( {
			id: 7,
			iat: 1516239022,
			exp: Date.now() / 1000 + 3600,
			...changes,
		} );
		await expect( Token.resolve() ).rejects.toThrow( /VIP_CLI_TOKEN/ );
		expect( keychainSpy ).not.toHaveBeenCalled();
	} );

	it( 'retains explicitly zero expiry as expired', () => {
		const token = new Token( tokenWithClaims( { id: 7, iat: 1516239022, exp: 0 } ) );
		expect( token.valid() ).toBe( false );
		expect( token.expired() ).toBe( true );
	} );

	it( 'accepts fractional numeric dates with a safe integer identity', async () => {
		process.env.VIP_CLI_TOKEN = tokenWithClaims( {
			id: Number.MAX_SAFE_INTEGER,
			iat: 1516239022.125,
			exp: Date.now() / 1000 + 3600.5,
		} );
		const { token } = await Token.resolve();
		expect( token.valid() ).toBe( true );
		expect( token.id ).toBe( Number.MAX_SAFE_INTEGER );
		expect( keychainSpy ).not.toHaveBeenCalled();
	} );
} );

// On macOS keytar reports every refusal, whatever the reason, with the same
// bare message.
describe( 'keychain failures', () => {
	const original = process.env.VIP_CLI_TOKEN;
	const nativeError = new Error( 'An unknown error occurred.' );
	let keychainSpy;
	let keychainDouble;

	beforeEach( () => {
		delete process.env.VIP_CLI_TOKEN;
		keychainDouble = {
			getPassword: jest.fn().mockRejectedValue( nativeError ),
			setPassword: jest.fn().mockRejectedValue( nativeError ),
			deletePassword: jest.fn().mockRejectedValue( nativeError ),
		};
		keychainSpy = jest
			.spyOn( require( '../../src/lib/keychain' ), 'getKeychain' )
			.mockResolvedValue( keychainDouble );
	} );

	afterEach( () => {
		keychainSpy.mockRestore();
		if ( original === undefined ) {
			delete process.env.VIP_CLI_TOKEN;
		} else {
			process.env.VIP_CLI_TOKEN = original;
		}
	} );

	it.each( [
		[
			'reading',
			() => Token.get(),
			'Unable to read VIP-CLI credentials from the system keychain: An unknown error occurred. ' +
				'To authenticate without the keychain, set VIP_CLI_TOKEN to a Personal Access Token from https://dashboard.wpvip.com/me/cli/token.',
		],
		[
			'saving',
			() => Token.set( 'raw' ),
			'Unable to save VIP-CLI credentials to the system keychain: An unknown error occurred. ' +
				'To authenticate without the keychain, set VIP_CLI_TOKEN to a Personal Access Token from https://dashboard.wpvip.com/me/cli/token.',
		],
		[
			// VIP_CLI_TOKEN would not log the user out.
			'removing',
			() => Token.purge(),
			'Unable to remove VIP-CLI credentials from the system keychain: An unknown error occurred. ' +
				'Retry from a session with keychain access, or delete the "vip-go-cli:http---localhost-4000" entry from your system keychain.',
		],
	] )(
		'explains a keychain failure when %s the stored token',
		async ( _label, action, message ) => {
			const error = await action().catch( err => err );

			expect( error ).toBeInstanceOf( KeychainError );
			expect( error ).toBeInstanceOf( UserError );
			expect( error.cause ).toBe( nativeError );
			expect( error.message ).toBe( message );
		}
	);

	it.each( [
		[ 'has no full stop', 'exit status 36', 'keychain: exit status 36. To' ],
		[ 'ends in a line break', 'Access is denied.\r\n', 'keychain: Access is denied. To' ],
		[ 'is empty', '', 'keychain. To' ],
	] )( 'punctuates a native message that %s', async ( _label, native, expected ) => {
		keychainDouble.getPassword.mockRejectedValueOnce( new Error( native ) );

		await expect( Token.get() ).rejects.toThrow( expected );
	} );

	it( 'does not blame the keychain for a failure of the credential file', async () => {
		const { Insecure } = require( '../../src/lib/keychain/insecure' );
		const fileError = new Error( 'EACCES: permission denied' );
		const fileStore = Object.create( Insecure.prototype );
		Object.assign( fileStore, keychainDouble );
		keychainDouble.getPassword.mockRejectedValue( fileError );
		fileStore.deletePassword = jest.fn().mockRejectedValue( fileError );
		fileStore.setPassword = jest.fn().mockRejectedValue( fileError );
		keychainSpy.mockResolvedValue( fileStore );

		await expect( Token.get() ).rejects.toBe( fileError );
		await expect( Token.set( 'raw' ) ).rejects.toBe( fileError );
		await expect( Token.purge() ).rejects.toBe( fileError );
	} );

	it( 'does not touch the keychain for an environment PAT', async () => {
		process.env.VIP_CLI_TOKEN =
			'eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwiaWQiOjcsImlhdCI6MTUxNjIzOTAyMn0.RTJMXHhhiaCxQberZ5Pre7SBU3Ci8EvCyaOXoqG3pNA';

		await expect( Token.get() ).resolves.toBeInstanceOf( Token );
		expect( keychainDouble.getPassword ).not.toHaveBeenCalled();
	} );
} );
