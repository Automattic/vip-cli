import { jwtDecode } from 'jwt-decode';
import { createHash, randomUUID } from 'node:crypto';

import { API_HOST, PRODUCTION_API_HOST } from './api/constants';
import { getKeychain, KeychainProbeError } from './keychain';
import { Insecure } from './keychain/insecure';
import UserError from './user-error';

import type { Keychain } from './keychain/keychain';

interface Payload {
	id?: unknown;
	iat?: unknown;
	exp?: unknown;
}

// JWT NumericDate values use seconds; keep both runtimes within JS Date's range.
function isNumericDate( value: unknown ): value is number {
	return typeof value === 'number' && Number.isFinite( value ) && Math.abs( value ) <= 8.64e12;
}

// Config
export const SERVICE = 'vip-go-cli';
export const ENV_TOKEN_NAME = 'VIP_CLI_TOKEN';
export const TOKEN_URL = 'https://dashboard.wpvip.com/me/cli/token';

export type TokenSource = 'environment' | 'stored';
export interface ResolvedToken {
	token: Token;
	source: TokenSource;
}

export class EnvTokenError extends Error {}

type KeychainOperation = 'read' | 'save' | 'remove' | 'revoke';

function describeKeychainFailure(
	operation: KeychainOperation
): [ failure: string, advice: string ] {
	const useEnvironmentToken = `To authenticate without the keychain, set ${ ENV_TOKEN_NAME } to a Personal Access Token from ${ TOKEN_URL }.`;
	// VIP_CLI_TOKEN does not log anyone out, so a failed logout must not suggest it.
	const removeByHand = `Retry from a session with keychain access, or delete the "${ Token.getServiceName() }" entry from your system keychain`;

	switch ( operation ) {
		case 'read':
			return [ 'read VIP-CLI credentials from the system keychain', useEnvironmentToken ];
		case 'save':
			return [ 'save VIP-CLI credentials to the system keychain', useEnvironmentToken ];
		case 'remove':
			return [ 'remove VIP-CLI credentials from the system keychain', `${ removeByHand }.` ];
		case 'revoke':
			return [
				'read VIP-CLI credentials from the system keychain to revoke them',
				`The stored token was kept. ${ removeByHand }, which leaves the token valid.`,
			];
	}
}

/**
 * The OS keychain refused an operation on the stored credential. The message
 * does not guess why: on macOS keytar reports a locked keychain, an access
 * prompt that was denied or cannot be shown, and everything else with the same
 * "An unknown error occurred.".
 */
export class KeychainError extends UserError {
	constructor( operation: KeychainOperation, cause: unknown ) {
		const [ failure, advice ] = describeKeychainFailure( operation );
		const reason = ( cause instanceof Error ? cause.message : String( cause ) )
			.trim()
			.replace( /\.$/, '' );
		const reasonSuffix = reason ? `: ${ reason }` : '';
		super( `Unable to ${ failure }${ reasonSuffix }. ${ advice }`, { cause } );
		this.name = 'KeychainError';
	}
}

async function withKeychain< T >(
	operation: KeychainOperation,
	action: ( keychain: Keychain ) => Promise< T >
): Promise< T > {
	const keychain = await getKeychain().catch( err => {
		if ( err instanceof KeychainProbeError ) {
			throw new KeychainError( 'read', err.cause );
		}
		throw err;
	} );
	try {
		return await action( keychain );
	} catch ( err ) {
		// Without a system keychain the credentials are in a file, whose errors
		// name the real problem.
		throw keychain instanceof Insecure ? err : new KeychainError( operation, err );
	}
}

const environmentUUIDs = new Map< string, string >();
export default class Token {
	private readonly _raw?: string;
	private readonly _id?: number;
	private readonly iat?: Date;
	private readonly exp?: Date;

	constructor( token: string ) {
		if ( ! token ) {
			return;
		}

		token = token.trim();
		if ( ! token.length ) {
			return;
		}

		const decodedToken = jwtDecode< Payload | null >( token );
		this._raw = token;

		if ( ! decodedToken || typeof decodedToken !== 'object' || Array.isArray( decodedToken ) ) {
			return;
		}
		const { id, iat, exp } = decodedToken;
		if (
			typeof id !== 'number' ||
			! Number.isSafeInteger( id ) ||
			id <= 0 ||
			! isNumericDate( iat ) ||
			iat <= 0 ||
			( 'exp' in decodedToken && ! isNumericDate( exp ) )
		) {
			return;
		}

		this._id = id;
		this.iat = new Date( iat * 1000 );
		if ( typeof exp === 'number' ) {
			this.exp = new Date( exp * 1000 );
		}
	}

	public valid(): boolean {
		if ( ! this._id ) {
			return false;
		}

		if ( ! this.iat ) {
			return false;
		}

		const now = new Date();
		if ( ! this.exp ) {
			return now > this.iat;
		}

		return now > this.iat && now < this.exp;
	}

	public expired(): boolean {
		if ( ! this.exp ) {
			return false;
		}

		const now = new Date();
		return now > this.exp;
	}

	public get id(): number {
		return this._id ?? NaN;
	}

	public get raw(): string {
		return this._raw ?? '';
	}

	public static async uuid(): Promise< string > {
		const environmentToken = process.env[ ENV_TOKEN_NAME ]?.trim();
		if ( environmentToken ) {
			const fingerprint = createHash( 'sha256' ).update( environmentToken ).digest( 'hex' );
			let uuid = environmentUUIDs.get( fingerprint );
			if ( ! uuid ) {
				uuid = randomUUID();
				environmentUUIDs.set( fingerprint, uuid );
			}
			return uuid;
		}
		const service = Token.getServiceName( '-uuid' );

		const keychain = await getKeychain();
		let _uuid = await keychain.getPassword( service );
		if ( ! _uuid ) {
			_uuid = randomUUID();
			await keychain.setPassword( service, _uuid );
		}

		return _uuid;
	}

	public static async setUuid( _uuid: string ): Promise< void > {
		const service = Token.getServiceName( '-uuid' );
		const keychain = await getKeychain();
		await keychain.setPassword( service, _uuid );
	}

	public static async set( token: string ): Promise< boolean > {
		const service = Token.getServiceName();
		return withKeychain( 'save', keychain => keychain.setPassword( service, token ) );
	}

	public static isEnvironmentSet(): boolean {
		return Boolean( process.env[ ENV_TOKEN_NAME ]?.trim() );
	}

	public static async resolve(): Promise< ResolvedToken > {
		const environmentToken = process.env[ ENV_TOKEN_NAME ]?.trim();
		if ( environmentToken ) {
			let token: Token;
			try {
				token = new Token( environmentToken );
			} catch {
				throw new EnvTokenError(
					`The token in ${ ENV_TOKEN_NAME } is malformed. Replace it with a Personal Access Token from ${ TOKEN_URL }, or unset ${ ENV_TOKEN_NAME } to use stored credentials.`
				);
			}
			if ( ! token.valid() ) {
				throw new EnvTokenError(
					`The token in ${ ENV_TOKEN_NAME } is expired or invalid. Replace it with a Personal Access Token from ${ TOKEN_URL }, or unset ${ ENV_TOKEN_NAME } to use stored credentials.`
				);
			}
			return { token, source: 'environment' };
		}

		const service = Token.getServiceName();
		const raw = await withKeychain( 'read', keychain => keychain.getPassword( service ) );
		return { token: new Token( raw ?? '' ), source: 'stored' };
	}

	public static async get(): Promise< Token > {
		return ( await Token.resolve() ).token;
	}

	public static async purge(): Promise< boolean > {
		const service = Token.getServiceName();
		return withKeychain( 'remove', keychain => keychain.deletePassword( service ) );
	}

	public static getServiceName( modifier: string = '' ): string {
		let service = SERVICE;

		if ( PRODUCTION_API_HOST !== API_HOST ) {
			const sanitized = API_HOST.replace( /[^a-z0-9]/gi, '-' );

			service = `${ SERVICE }:${ sanitized }`;
		}

		return `${ service }${ modifier }`;
	}
}
