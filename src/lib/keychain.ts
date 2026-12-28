import debugLib from 'debug';

import { Insecure } from './keychain/insecure';
import UserError from './user-error';

import type { Keychain } from './keychain/keychain';

let keychain: Keychain;
const debug = debugLib( '@automattic/vip:keychain' );

export class KeychainProbeError extends UserError {
	constructor( cause: unknown ) {
		super( 'Unable to read from the system keychain. Retry from a session with keychain access.', {
			cause,
		} );
		this.name = 'KeychainProbeError';
	}
}

export async function getKeychain(): Promise< Keychain > {
	if ( keychain !== undefined ) {
		return keychain;
	}

	let secure: Keychain;
	try {
		const { Secure } = await import( './keychain/secure.js' );
		secure = new Secure();
	} catch ( error ) {
		debug( 'Cannot load Secure keychain; falling back to Insecure keychain (Details: %o)', error );
		keychain = new Insecure( 'vip-go-cli' );
		return keychain;
	}

	try {
		// A missing item resolves to null. A rejected lookup might mean the store is locked.
		await secure.getPassword( 'non-existent-password-fraude-perit-virtus' );
	} catch ( error ) {
		if ( process.platform !== 'linux' ) {
			throw new KeychainProbeError( error );
		}

		debug( 'Cannot probe Secure keychain; falling back to Insecure keychain (Details: %o)', error );
		keychain = new Insecure( 'vip-go-cli' );
		return keychain;
	}

	debug( 'Using Secure keychain' );
	keychain = secure;
	return keychain;
}
