#!/usr/bin/env node

import chalk from 'chalk';

import command from '../lib/cli/command';
import { appQuery, getEnvVar } from '../lib/envvar/api';
import { debug, getEnvContext } from '../lib/envvar/logging';
import { trackEvent } from '../lib/tracker';

const baseUsage = 'vip config envvar get';
const exampleUsage = 'vip @example-app.develop config envvar get';

// Command examples
const examples = [
	{
		usage: `${ exampleUsage } MY_VARIABLE`,
		description: 'Retrieve the value of the environment variable "MY_VARIABLE".',
	},
];

/**
 * @param {string[]} arg
 * @param {object} opt
 * @return {Promise<void>}
 */
export async function getEnvVarCommand( arg, opt ) {
	// Help the user by uppercasing input.
	const name = arg[ 0 ].trim().toUpperCase();

	// A pasted NAME=value must never become part of a Tracks event.
	const [ trackedName ] = name.split( '=', 1 );
	const trackingParams = {
		app_id: opt.app.id,
		command: `${ baseUsage } ${ trackedName }`,
		env_id: opt.env.id,
		org_id: opt.app.organization.id,
		org_sfid: opt.app.organization.salesforceId,
		variable_name: trackedName,
	};

	debug(
		`Request: Get environment variable ${ JSON.stringify( name ) } for ${ getEnvContext(
			opt.app,
			opt.env
		) }`
	);
	await trackEvent( 'envvar_get_command_execute', trackingParams );

	const envvar = await getEnvVar( opt.app.id, opt.env.id, name ).catch( async err => {
		await trackEvent( 'envvar_get_query_error', { ...trackingParams, error: err.message } );

		throw err;
	} );

	await trackEvent( 'envvar_get_command_success', trackingParams );

	if ( ! envvar ) {
		const message = `The environment variable ${ JSON.stringify( name ) } does not exist`;
		console.log( chalk.yellow( message ) );
		process.exit();
	}

	console.log( envvar.value );
}

command( {
	appContext: true,
	appQuery,
	envContext: true,
	requiredArgs: 1,
	usage: `${ baseUsage } <VARIABLE_NAME>`,
} )
	.examples( examples )
	.argv( process.argv, getEnvVarCommand );
