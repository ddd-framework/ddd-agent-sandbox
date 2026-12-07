<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceZones;
use DDD\Domain\AI\Services\Sandboxes\Agents\Drive\SandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;

/**
 * The shell starts in `work/<conversation>/`, every other path the agent reads is relative to /workspace: a failed
 * command that named a workspace path relative to its cwd gets the /workspace form of that path (the stderr lines of
 * a real turn). A file of a connected drive (`external/<id>`) is never in the workspace: its line names the copyFiles
 * route into the own drive, whatever the cwd.
 */
class SandboxCwdRelativePathHintTest extends TestCase
{
    protected const string CWD = '/workspace/work/conversation-31183';

    public function testEveryNotFoundFormOfARelativePathGetsItsWorkspaceForm(): void
    {
        $stderrHead = implode("\n", [
            "ls: cannot access 'drivespaces/': No such file or directory",
            "head: cannot open 'drivespaces/library/drive-smoke.md' for reading: No such file or directory",
            'cat: w11-test/notiz.md: No such file or directory',
            'bash: line 1: cd: ./out/reports: No such file or directory',
            "FileNotFoundError: [Errno 2] No such file or directory: 'inbox/export.csv'",
        ]);

        $hintLines = SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, $stderrHead));

        self::assertSame([
            'paths: relative paths start in your cwd /workspace/work/conversation-31183/; workspace paths (drive status, changed:, drivespaces/) are relative to /workspace. Did you mean:',
            '  /workspace/drivespaces/',
            '  /workspace/drivespaces/library/drive-smoke.md',
            '  /workspace/w11-test/notiz.md',
        ], $hintLines);

        $stderrOfCdAndPython = implode("\n", array_slice(explode("\n", $stderrHead), 3));
        self::assertSame(
            ['  /workspace/out/reports', '  /workspace/inbox/export.csv'],
            array_slice(SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, $stderrOfCdAndPython)), 1)
        );
    }

    public function testNoHintForASuccessAnAbsolutePathOrACwdOfTheWorkspaceItself(): void
    {
        $relativeNotFound = 'cat: w11-test/notiz.md: No such file or directory';

        self::assertSame([], SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(0, $relativeNotFound)));
        self::assertSame([], SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, 'cat: /workspace/a.md: No such file or directory')));
        self::assertSame([], SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, "ls: cannot access '../x': No such file or directory")));
        self::assertSame([], SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, $relativeNotFound, '/workspace')));
        self::assertSame([], SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, 'grep: pattern not found')));
    }

    public function testAMissingFileOfAConnectedDriveGetsTheRouteIntoTheOwnDriveWhateverTheCwd(): void
    {
        $stderrHead = implode("\n", [
            "FileNotFoundError: [Errno 2] No such file or directory: 'external/178'",
            'cat: w11-test/notiz.md: No such file or directory',
        ]);
        $routeLine = 'external/178 is a file of a connected drive, which the sandbox does not reach. Copy it into the own drive first: copyFiles {"paths": ["external/178"], "to": "inbox/<task>"}; at the next sandbox call the copies are below /workspace/inbox/<task>/, use those paths (a deck, a script, viewWorkspaceImages).';

        $hintLines = SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, $stderrHead));
        self::assertSame($routeLine, $hintLines[array_key_last($hintLines)]);
        self::assertNotContains('  /workspace/external/178', $hintLines, 'no workspace form for a file the workspace never holds');
        self::assertSame(
            [str_replace(['external/178 is a file', 'Copy it', '["external/178"]'], ['external/178, external/179 are files', 'Copy them', '["external/178","external/179"]'], $routeLine)],
            SandboxWorkspaceZones::buildCwdRelativePathHintLines($this->buildExecAnswer(1, "cat: /workspace/external/178: No such file or directory\ncat: external/179: No such file or directory", '/workspace'))
        );
    }

    public function testTheStateNoteNamesTheConnectedDrivesAndTheirRoute(): void
    {
        self::assertSame(
            'connected drives ("Google Drive Anna"): not in /workspace. A file of one (`external/<id>`) is copied into the own drive first: copyFiles {"paths": ["external/<id>"], "to": "inbox/<task>"}; the copy is below /workspace/inbox/<task>/ at the next call.',
            SandboxDriveWorkspaceStoreService::buildExternalDrivesStateLine(['Google Drive Anna'])
        );
    }

    /**
     * @return array<string, mixed>
     */
    protected function buildExecAnswer(int $exitCode, string $stderrHead, string $cwd = self::CWD): array
    {
        return ['exitCode' => $exitCode, 'cwd' => $cwd, 'stderr' => ['head' => $stderrHead, 'tail' => '']];
    }
}
