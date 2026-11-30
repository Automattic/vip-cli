#!/usr/bin/env node

import '../lib/node-version-check';

import chalk from 'chalk';
import debugLib from 'debug';
import path from 'node:path';

import command, { containsAppEnvArgument } from '../lib/cli/command';
import config from '../lib/cli/config';
import * as exit from '../lib/cli/exit';
import Token, { EnvTokenError, ENV_TOKEN_NAME } from '../lib/token';

const debug = debugLib( '@automattic/vip:bin:vip' );

if ( config && config.environment !== 'production' ) {
	debug( `${ chalk.bgYellow( 'WARNING:' ) } RUNNING DEV VERSION OF @automattic/vip` );
	debug(
		'You should `npm link` your locally checked out copy of this repo as part of your development setup.'
	);
}

// Config
const tokenURL = 'https://dashboard.wpvip.com/me/cli/token';
const customDeployToken = process.env.WPVIP_DEPLOY_TOKEN;

const runCmd = async function () {
	const cmd = command( { commandDirectory: path.join( __dirname, '../commands' ) } );
	cmd
		.command( 'logout', 'Log out the current authenticated VIP-CLI user.' )
		.command(
			'app',
			'Interact with applications that the current authenticated VIP-CLI user has permission to access.'
		)
		.command( 'backup', 'Generate a backup of an environment.' )
		.command( 'cache', 'Manage page cache for an environment.' )
		.command( 'config', 'Manage environment configurations.' )
		.command( 'dev-env', 'Create and manage VIP Local Development Environments.' )
		.command( 'edge-workers', 'Scaffold, compile, and deploy WASM edge workers.' )
		.command( 'export', 'Export a copy of data associated with an environment.' )
		.command( 'import', 'Import media or SQL database files to an environment.' )
		.command( 'logs', 'Retrieve Runtime Logs from an environment.' )
		.command(
			'search-replace',
			'Search for a string in a local SQL file and replace it with a new string.'
		)
		.command( 'slowlogs', 'Retrieve MySQL slow query logs from an environment.' )
		.command( 'db', "Access an environment's database." )
		.command( 'defensive-mode', 'Manage VIP defensive mode for an environment.' )
		.command( 'sync', 'Sync the database from production to a non-production environment.' )
		.command( 'whoami', 'Retrieve details about the current authenticated VIP-CLI user.' )
		.command( 'wp', 'Execute a WP-CLI command against an environment.' );

	await cmd.argv( process.argv );
};

function doesArgvHaveAtLeastOneParam( argv: string[], params: string[] ): boolean {
	return argv.some( arg => params.includes( arg ) );
}

async function runLoginFlow() {
	// Login dependencies are loaded only when authentication is requested.
	// eslint-disable-next-line @typescript-eslint/no-require-imports
	const { prompt } = require( 'enquirer' ) as typeof import('enquirer');
	// eslint-disable-next-line @typescript-eslint/no-require-imports
	const { aliasUser, trackEvent } = require( '../lib/tracker' ) as typeof import('../lib/tracker');
	const { default: tokenCache } =
		// eslint-disable-next-line @typescript-eslint/no-require-imports
		require( '../lib/rechallenge/token-cache' ) as typeof import('../lib/rechallenge/token-cache');

	console.log();
	console.log( '   _    __ ________         ________    ____' );
	console.log( '  | |  / //  _/ __        / ____/ /   /  _/' );
	console.log( '  | | / / / // /_/ /______/ /   / /    / /  ' );
	console.log( '  | |/ /_/ // ____//_____/ /___/ /____/ /   ' );
	console.log( '  |___//___/_/           ____/_____/___/   ' );
	console.log();
	console.log( '  VIP-CLI is your tool for interacting with and managing your VIP applications.' );
	console.log();

	console.log(
		'  Authenticate your installation of VIP-CLI with your Personal Access Token. This URL will be opened in your web browser automatically so that you can retrieve your token: ' +
			tokenURL
	);
	console.log();

	await trackEvent( 'login_command_execute' );

	const answer = await prompt< { continue: boolean } >( {
		type: 'confirm',
		name: 'continue',
		message: 'Ready to authenticate?',
	} );

	if ( ! answer.continue ) {
		await trackEvent( 'login_command_browser_cancelled' );

		return null;
	}

	const { default: open } = await import( 'open' );

	void open( tokenURL, { wait: false } );

	await trackEvent( 'login_command_browser_opened' );

	const { token: tokenInput } = await prompt< { token: string } >( {
		type: 'password',
		name: 'token',
		message: 'Access Token:',
	} );

	let token;
	try {
		token = new Token( tokenInput );
	} catch ( err ) {
		console.log( 'The token provided is malformed. Please check the token and try again.' );

		await trackEvent( 'login_command_token_submit_error', {
			error: ( err as Error ).message,
		} );

		return null;
	}

	if ( token.expired() ) {
		console.log( 'The token provided is expired. Please log in again to refresh the token.' );

		await trackEvent( 'login_command_token_submit_error', { error: 'expired' } );

		return null;
	}

	if ( ! token.valid() ) {
		console.log( 'The provided token is not valid. Please log in again to refresh the token.' );

		await trackEvent( 'login_command_token_submit_error', { error: 'invalid' } );

		return null;
	}

	try {
		await Token.set( token.raw );
	} catch ( err ) {
		await trackEvent( 'login_command_token_submit_error', {
			error: ( err as Error ).message,
		} );

		throw err;
	}

	// Elevated tokens are keyed by API host + scope, not by user identity. Drop any
	// cached elevation from a previous login so it cannot carry across identities.
	await tokenCache.clearAll();

	// De-anonymize user for tracking
	await aliasUser( token.id );

	await trackEvent( 'login_command_token_submit_success' );

	return token;
}

const rootCmd = async function () {
	const isHelpCommand = doesArgvHaveAtLeastOneParam( process.argv, [ 'help', '-h', '--help' ] );
	const isVersionCommand = doesArgvHaveAtLeastOneParam( process.argv, [ '-v', '--version' ] );
	const isLogoutCommand = doesArgvHaveAtLeastOneParam( process.argv, [ 'logout' ] );
	const isLoginCommand = doesArgvHaveAtLeastOneParam( process.argv, [ 'login' ] );
	const isDevEnvCommandWithoutEnv =
		doesArgvHaveAtLeastOneParam( process.argv, [ 'dev-env' ] ) &&
		! containsAppEnvArgument( process.argv );
	const isCustomDeployCmdWithKey =
		doesArgvHaveAtLeastOneParam( process.argv, [ 'deploy' ] ) && Boolean( customDeployToken );

	debug( 'Argv:', process.argv );

	if ( isLoginCommand && Token.isEnvironmentSet() ) {
		exit.withError(
			`${ ENV_TOKEN_NAME } is active. Unset it before using \`vip login\` to store a different token.`
		);
	}

	const skipsLogin =
		! isLoginCommand &&
		( isLogoutCommand ||
			isHelpCommand ||
			isVersionCommand ||
			isDevEnvCommandWithoutEnv ||
			isCustomDeployCmdWithKey );
	let token: Token | null | undefined;
	if ( ! skipsLogin ) {
		try {
			token = await Token.get();
		} catch ( err ) {
			if ( err instanceof EnvTokenError ) {
				exit.withError( err.message );
			}
			throw err;
		}
	}

	if ( skipsLogin || ( ! isLoginCommand && token?.valid() ) ) {
		await runCmd();
	} else {
		token = await runLoginFlow();
		if ( ! token ) {
			return;
		}

		if ( isLoginCommand ) {
			console.log( 'You are now logged in - see `vip -h` for a list of available commands.' );

			process.exit();
		}

		await runCmd();
	}
};

// We may end up having an unhandled rejection here :-(
void rootCmd();
