/**
 * @format
 */

import searchReplaceLib from '@automattic/vip-search-replace';
import fs from 'fs';
import path from 'path';

import * as prompt from '../../src/lib/cli/prompt';
import { searchAndReplace } from '../../src/lib/search-and-replace';
import { trackEvent } from '../../src/lib/tracker';
import * as utils from '../../src/lib/utils';
jest.mock( '../../src/lib/tracker', () => ( { trackEvent: jest.fn() } ) );
// Import prompt as a module since that's how we implement it in lib/search-and-replace.js,
// as opposed to importing prompt.confirm on its own

global.console = { log: jest.fn(), error: jest.fn() };

const fixtureDir = path.resolve( __dirname, '..', '..', '__fixtures__' );
const testFilePath = path.resolve( fixtureDir, 'client-file-uploader', 'tinyfile.txt' );

let searchReplaceBinaryFilename = `go-search-replace-test-${ process.platform }-${ process.arch }`;
if ( 'win32' === process.platform ) {
	searchReplaceBinaryFilename += '.exe';
}

const binary = path.resolve( fixtureDir, 'search-replace-binaries', searchReplaceBinaryFilename );

// Mock console.log()
jest.spyOn( global.console, 'log' );

describe( 'lib/search-and-replace', () => {
	let ownedDirs;
	beforeEach( () => {
		ownedDirs = [];
		const makeTempDir = utils.makeTempDir;
		jest.spyOn( utils, 'makeTempDir' ).mockImplementation( ( ...args ) => {
			const dir = makeTempDir( ...args );
			ownedDirs.push( dir );
			return dir;
		} );
	} );
	afterEach( async () => {
		jest.restoreAllMocks();
		await Promise.all(
			ownedDirs.map( dir => fs.promises.rm( dir, { recursive: true, force: true } ) )
		);
	} );
	it( 'should throw for empty pair array', async () => {
		const promise = searchAndReplace( testFilePath, [], {}, binary );
		await expect( promise ).rejects.toEqual(
			new Error( 'No search and replace parameters provided.' )
		);
	} );
	it( 'should throw for empty pair string', async () => {
		const promise = searchAndReplace( testFilePath, '', {}, binary );
		await expect( promise ).rejects.toEqual(
			new Error( 'No search and replace parameters provided.' )
		);
	} );
	it( 'will accept and use a string of replacement pairs (when one replacement provided)', async () => {
		// Mock the confirmation prompt so it doesn't actually prompt, and manipulate the resolved value
		const promptMock = await jest.spyOn( prompt, 'confirm' ).mockResolvedValue( true );

		const { usingStdOut, outputFileName } = await searchAndReplace(
			testFilePath,
			'ohai,ohHey',
			{ output: true },
			binary
		);

		expect( trackEvent ).toHaveBeenLastCalledWith( 'searchreplace_completed', {
			file_size: fs.statSync( testFilePath ).size,
			sqldump_type: 'MYSQLDUMP',
			time_to_run: expect.any( Number ),
		} );
		expect( usingStdOut ).toBe( false );
		expect( outputFileName ).not.toBe( testFilePath );
		expect( ownedDirs ).toContain( path.dirname( outputFileName ) );

		const fileContents = fs.readFileSync( outputFileName, { encoding: 'utf-8' } );

		expect( fileContents ).toContain( 'ohHey' );
		expect( fileContents ).not.toContain( 'ohai' );

		promptMock.mockClear(); // Clear the mock
	} );

	it( 'will accept and use an array of replacement pairs (when multiple replacement provided)', async () => {
		const { usingStdOut, outputFileName } = await searchAndReplace(
			testFilePath,
			[ 'ohai,ohHey', 'purty,pretty' ],
			{ output: true },
			binary
		);

		expect( usingStdOut ).toBe( false );
		expect( outputFileName ).not.toBe( testFilePath );
		expect( ownedDirs ).toContain( path.dirname( outputFileName ) );

		const fileContents = fs.readFileSync( outputFileName, { encoding: 'utf-8' } );
		expect( fileContents ).toContain( 'ohHey' );
		expect( fileContents ).not.toContain( 'ohai' );
		expect( fileContents ).toContain( 'pretty' );
		expect( fileContents ).not.toContain( 'purty' );
	} );

	it( 'will remove whitespace from the beginning and end of pairs', async () => {
		jest.spyOn( searchReplaceLib, 'replace' );
		const replaceSpy = searchReplaceLib.replace;

		await searchAndReplace(
			testFilePath,
			[ ' ohai		,\t\n\tohHey\t\n\r', '	  purty		, \t\n\rpretty\t\n ' ], // tabs spaces, LFs
			{ output: true },
			binary
		);

		expect( replaceSpy ).toHaveBeenCalledWith(
			expect.any( Object ),
			[ 'ohai', 'ohHey', 'purty', 'pretty' ],
			expect.anything()
		);

		replaceSpy.mockClear();
	} );
} );
