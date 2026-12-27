import * as vscode from 'vscode';
import { LanguageClientOptions } from 'vscode-languageclient';

export const ALLOY_MODE = { language: 'grafana-alloy' };

export function getBaseClientOptions(outputChannel: vscode.OutputChannel | undefined): LanguageClientOptions {
	return {
		documentSelector: [ALLOY_MODE],
		outputChannel,
		synchronize: {
			fileEvents: vscode.workspace.createFileSystemWatcher('**/*.alloy'),
		},
		markdown: {
			// Hovers include text from user modules: never let it carry `command:` links.
			isTrusted: false,
			supportHtml: true,
		},
	};
}

export function registerCommonCommands(
	context: vscode.ExtensionContext,
	outputChannel: vscode.OutputChannel | undefined
) {
	context.subscriptions.push(
		vscode.commands.registerCommand(
			'alloy.showReferences',
			async (uri: string, position: { line: number, character: number }) => {
				const targetUri = vscode.Uri.parse(uri);
				const targetPosition = new vscode.Position(position.line, position.character);

				// Always request references from the LSP at this position
				const locations = await vscode.commands.executeCommand<vscode.Location[]>(
					'vscode.executeReferenceProvider',
					targetUri,
					targetPosition
				);

				if (locations && locations.length > 0) {
					await vscode.commands.executeCommand(
						'editor.action.showReferences',
						targetUri,
						targetPosition,
						locations
					);
				} else {
					// Fallback to manual trigger if provider returns nothing
					await vscode.commands.executeCommand('editor.action.referenceSearch.trigger');
				}
			})
	);
}
