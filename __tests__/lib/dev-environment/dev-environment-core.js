import { expect, jest } from '@jest/globals';
import enquirer from 'enquirer';
import fs from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import path from 'node:path';
import { fetch } from 'undici';

import app from '../../../src/lib/api/app';
import {
	DEV_ENVIRONMENT_NOT_FOUND,
	DEV_ENVIRONMENT_VERSION,
	DEV_ENVIRONMENT_WORDPRESS_CACHE_KEY,
} from '../../../src/lib/constants/dev-environment';
import { resolvePath } from '../../../src/lib/dev-environment/dev-environment-cli';
import {
	getEnvironmentPath,
	createEnvironment,
	startEnvironment,
	destroyEnvironment,
	getApplicationInformation,
	resolveImportPath,
	readEnvironmentData,
	getVersionList,
} from '../../../src/lib/dev-environment/dev-environment-core';
import * as lando from '../../../src/lib/dev-environment/dev-environment-lando';
import { searchAndReplace } from '../../../src/lib/search-and-replace';
import { xdgData } from '../../../src/lib/xdg-data';
import * as xdg from '../../../src/lib/xdg-data';

jest.mock( '../../../src/lib/api/app' );
jest.mock( '../../../src/lib/search-and-replace' );
jest.mock( '../../../src/lib/dev-environment/dev-environment-cli' );
jest.mock( 'undici', () => {
	const actual = jest.requireActual( 'undici' );
	return { ...actual, fetch: jest.fn() };
} );

describe( 'lib/dev-environment/dev-environment-core', () => {
	beforeEach( () => {
		jest.resetAllMocks();
		jest.restoreAllMocks();
	} );

	describe( 'getVersionList', () => {
		let dataPath;

		beforeEach( () => {
			dataPath = fs.mkdtempSync( path.join( tmpdir(), 'vip-wordpress-versions-' ) );
			jest.spyOn( xdg, 'xdgData' ).mockReturnValue( dataPath );
			fetch.mockRejectedValue( new Error( 'Manifest unavailable' ) );
			jest.spyOn( console, 'log' ).mockImplementation( () => {} );
		} );

		afterEach( () => {
			jest.restoreAllMocks();
			fs.rmSync( dataPath, { recursive: true, force: true } );
		} );

		it( 'offers WordPress 7.2 and trunk when the manifest and cache are unavailable', async () => {
			await expect( getVersionList() ).resolves.toEqual( [
				{ ref: '7.2', tag: '7.2', cacheable: true, locked: true, prerelease: false },
				{ ref: 'HEAD', tag: 'trunk', cacheable: false, locked: false, prerelease: true },
			] );
		} );

		it( 'prefers a stale cached manifest when the refresh fails', async () => {
			const cacheDirectory = path.join( dataPath, 'vip' );
			const cacheFile = path.join( cacheDirectory, DEV_ENVIRONMENT_WORDPRESS_CACHE_KEY );
			const cachedVersions = [
				{ ref: '7.1.5', tag: '7.1', cacheable: true, locked: true, prerelease: false },
			];
			fs.mkdirSync( cacheDirectory );
			fs.writeFileSync( cacheFile, JSON.stringify( cachedVersions ) );
			fs.utimesSync( cacheFile, 0, 0 );

			await expect( getVersionList() ).resolves.toEqual( cachedVersions );
		} );
	} );

	describe( 'createEnvironment', () => {
		it( 'should throw for existing folder', () => {
			const slug = 'foo';
			jest.spyOn( fs, 'existsSync' ).mockReturnValueOnce( true );

			const promise = createEnvironment( {}, { siteSlug: slug } );

			return expect( promise ).rejects.toEqual( new Error( 'Environment already exists.' ) );
		} );
	} );
	describe( 'startEnvironment', () => {
		it( 'refreshes old images and rebuilds even with skipRebuild', async () => {
			const temp = fs.mkdtempSync( path.join( tmpdir(), 'vip-version-refresh-' ) );
			const stopped = new Error( 'stop before container operations' );
			jest.spyOn( xdg, 'xdgData' ).mockReturnValue( temp );
			jest.spyOn( lando, 'getProxyContainer' ).mockResolvedValue( { State: { Running: true } } );
			jest.spyOn( lando, 'landoRebuild' ).mockRejectedValue( stopped );
			jest.spyOn( lando, 'landoStart' ).mockRejectedValue( stopped );
			const instancePath = getEnvironmentPath( 'old' );
			fs.mkdirSync( instancePath, { recursive: true } );
			fs.writeFileSync(
				path.join( instancePath, 'instance_data.json' ),
				JSON.stringify( {
					siteSlug: 'old',
					wpTitle: 'Old environment',
					multisite: false,
					mediaRedirectDomain: '',
					version: '2.3.5',
					pullAfter: Date.now() + 86400000,
					wordpress: { mode: 'image', tag: '6.8' },
					muPlugins: { mode: 'image' },
					appCode: { mode: 'image' },
				} )
			);
			try {
				await expect(
					startEnvironment( { config: { domain: 'vipdev.test' } }, 'old', {
						skipRebuild: true,
						skipWpVersionsCheck: true,
					} )
				).rejects.toBe( stopped );
				expect( lando.landoRebuild ).toHaveBeenCalled();
				expect( lando.landoStart ).not.toHaveBeenCalled();
				expect( readEnvironmentData( 'old' ) ).toMatchObject( {
					version: DEV_ENVIRONMENT_VERSION,
					pullAfter: 0,
				} );
			} finally {
				fs.rmSync( temp, { recursive: true, force: true } );
			}
		} );

		it( 'should throw for NON existing folder', async () => {
			const slug = 'foo';
			const expectedPath = getEnvironmentPath( slug );
			const _originalExistsSync = fs.existsSync;
			jest.spyOn( fs, 'existsSync' ).mockImplementation( fpath => {
				if ( fpath === expectedPath ) {
					return false;
				}

				return _originalExistsSync( fpath );
			} );

			const promise = startEnvironment( {}, slug, {
				skipRebuild: false,
				skipWpVersionsCheck: true,
			} );

			return expect( promise ).rejects.toEqual( new Error( DEV_ENVIRONMENT_NOT_FOUND ) );
		} );
	} );
	describe( 'destroyEnvironment', () => {
		it( 'should throw for NON existing folder', async () => {
			delete process.env.DEBUG;
			const slug = 'foo';
			const expectedPath = getEnvironmentPath( slug );
			const _originalExistsSync = fs.existsSync;
			jest.spyOn( fs, 'existsSync' ).mockImplementation( fpath => {
				if ( fpath === expectedPath ) {
					return false;
				}

				return _originalExistsSync( fpath );
			} );

			const promise = destroyEnvironment( {}, slug, true );

			return expect( promise ).rejects.toEqual( new Error( DEV_ENVIRONMENT_NOT_FOUND ) );
		} );
	} );

	describe( 'getEnvironmentPath', () => {
		it( 'should throw for empty name', () => {
			expect( () => getEnvironmentPath( '' ) ).toThrow( new Error( 'Name was not provided' ) );
		} );

		it( 'should return correct location from xdg', () => {
			const name = 'foo';
			const filePath = getEnvironmentPath( name );

			const expectedPath = path.normalize( `${ xdgData() }/vip/dev-environment/${ name }` );

			expect( filePath ).toBe( expectedPath );
		} );
	} );
	describe( 'getApplicationInformation', () => {
		it.each( [
			{
				// base app info
				appId: 123,
				envType: null,
				response: {
					id: 123,
					name: 'foo',
					repository: {
						htmlUrl: 'www.nice.repo',
					},
				},
				expected: {
					id: 123,
					name: 'foo',
					repository: 'www.nice.repo',
				},
			},
			{
				// takes the env if there is just one
				appId: 123,
				envType: null,
				response: {
					id: 123,
					name: 'foo',
					repository: {
						htmlUrl: 'www.nice.repo',
					},
					environments: [
						{
							name: 'envName',
							type: 'develop',
							branch: 'dev',
							isMultisite: true,
						},
					],
				},
				expected: {
					id: 123,
					name: 'foo',
					repository: 'www.nice.repo',
					environment: {
						name: 'envName',
						type: 'develop',
						branch: 'dev',
						isMultisite: true,
						primaryDomain: '',
						php: '',
						wordpress: '',
						integrations: {},
						envVars: {},
					},
				},
			},
			{
				// Does NOT take an env if there is more than one
				appId: 123,
				envType: null,
				response: {
					id: 123,
					name: 'foo',
					repository: {
						htmlUrl: 'www.nice.repo',
					},
					environments: [
						{
							name: 'envName',
						},
						{
							name: 'envName2',
						},
					],
				},
				expected: {
					id: 123,
					name: 'foo',
					repository: 'www.nice.repo',
				},
			},
			{
				// picks env with correct type if type provided
				appId: 123,
				envType: 'develop',
				response: {
					id: 123,
					name: 'foo',
					repository: {
						htmlUrl: 'www.nice.repo',
					},
					environments: [
						{
							name: 'devName',
							type: 'develop',
							branch: 'dev',
							isMultisite: true,
							primaryDomain: {
								name: 'test.develop.com',
							},
							softwareSettings: {
								php: {
									current: {
										version: '8.1',
									},
								},
								wordpress: {
									current: {
										version: '6.2',
									},
								},
							},
							integrations: {},
							envVars: {},
						},
						{
							name: 'prodName',
							type: 'production',
							branch: 'prod',
							isMultisite: true,
						},
					],
				},
				expected: {
					id: 123,
					name: 'foo',
					repository: 'www.nice.repo',
					environment: {
						name: 'devName',
						type: 'develop',
						branch: 'dev',
						isMultisite: true,
						primaryDomain: 'test.develop.com',
						php: '8.1',
						wordpress: '6.2',
						integrations: {},
						envVars: {},
					},
				},
			},
			{
				// Does not pick env with incorrect type if type provided (even if there is just one)
				appId: 123,
				envType: 'develop',
				response: {
					id: 123,
					name: 'foo',
					repository: {
						htmlUrl: 'www.nice.repo',
					},
					environments: [
						{
							name: 'prodName',
							type: 'production',
							branch: 'prod',
							isMultisite: true,
						},
					],
				},
				expected: {
					id: 123,
					name: 'foo',
					repository: 'www.nice.repo',
				},
			},
		] )( 'should parse query result %p', async input => {
			app.mockResolvedValue( input.response );

			jest.spyOn( enquirer, 'prompt' ).mockImplementation().mockResolvedValue( { env: '' } );

			const result = await getApplicationInformation( input.appId, input.envType );

			expect( result ).toStrictEqual( input.expected );
		} );
	} );
	describe( 'resolveImportPath', () => {
		it( 'should throw if file does not exist', async () => {
			jest.spyOn( fs, 'existsSync' ).mockReturnValue( false ); // import file does not exist

			const promise = resolveImportPath( 'foo', 'testfile.sql', null, false );

			expect( searchAndReplace ).not.toHaveBeenCalled();

			await expect( promise ).rejects.toEqual(
				new Error(
					'The provided file undefined does not exist or it is not valid (see "--help" for examples)'
				)
			);
		} );

		it( 'should resolve the path', () => {
			jest.spyOn( fs, 'existsSync' ).mockReturnValue( true );
			jest.spyOn( fs, 'lstatSync' ).mockReturnValue( { isDirectory: () => false } );

			const resolvedPath = `${ homedir() }/testfile.sql`;
			resolvePath.mockReturnValue( resolvedPath );

			const promise = resolveImportPath( 'foo', 'testfile.sql', null, false );

			expect( searchAndReplace ).not.toHaveBeenCalled();

			return expect( promise ).resolves.toEqual( resolvedPath );
		} );

		it( 'should call search and replace not in place with the proper arguments', () => {
			searchAndReplace.mockReturnValue( {
				outputFileName: 'testfile.sql',
			} );
			const resolvedPath = `${ homedir() }/testfile.sql`;
			resolvePath.mockReturnValue( resolvedPath );

			jest.spyOn( fs, 'existsSync' ).mockReturnValue( true );
			jest.spyOn( fs, 'lstatSync' ).mockReturnValue( { isDirectory: () => false } );

			const searchReplace = 'testsite.com,testsite.net';

			const promise = resolveImportPath( 'foo', 'testfile.sql', searchReplace, false );

			expect( searchAndReplace ).toHaveBeenCalledTimes( 1 );
			expect( searchAndReplace ).toHaveBeenLastCalledWith( resolvedPath, searchReplace, {
				isImport: true,
				output: true,
				inPlace: false,
			} );

			return expect( promise ).resolves.toEqual( 'testfile.sql' );
		} );

		it( 'should call search and replace in place with the proper arguments', async () => {
			searchAndReplace.mockReturnValue( {
				outputFileName: 'testfile.sql',
			} );
			const resolvedPath = `${ homedir() }/testfile.sql`;
			resolvePath.mockReturnValue( resolvedPath );
			const searchReplace = 'testsite.com,testsite.net';

			jest.spyOn( fs, 'existsSync' ).mockReturnValue( true );
			jest.spyOn( fs, 'lstatSync' ).mockReturnValue( { isDirectory: () => false } );
			jest.spyOn( fs, 'copyFileSync' ).mockReturnValue( undefined );

			await resolveImportPath( 'foo', 'testfile.sql', searchReplace, true );

			expect( searchAndReplace ).toHaveBeenCalledTimes( 1 );
			expect( searchAndReplace ).toHaveBeenLastCalledWith( resolvedPath, searchReplace, {
				isImport: true,
				output: true,
				inPlace: true,
			} );
		} );
	} );

	describe( 'readEnvironmentData', () => {
		it( 'should throw an error when the file is not readable', () => {
			jest.spyOn( fs, 'readFileSync' ).mockImplementation( () => {
				throw new Error( 'EACCESS' );
			} );

			expect( () => readEnvironmentData( 'foo' ) ).toThrow(
				expect.objectContaining( {
					message: expect.stringContaining( 'There was an error reading file' ),
				} )
			);
		} );

		it( 'should throw when the file cannot be parsed', () => {
			jest.spyOn( fs, 'readFileSync' ).mockReturnValueOnce( '{' );

			expect( () => readEnvironmentData( 'foo' ) ).toThrow(
				expect.objectContaining( {
					message: expect.stringContaining( 'There was an error parsing file' ),
				} )
			);
		} );
	} );
} );
