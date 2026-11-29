<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceZones;
use PHPUnit\Framework\TestCase;

/**
 * The shell starts in `work/<conversation>/`, every other path the agent reads is relative to /workspace: a failed
 * command that named a workspace path relative to its cwd gets the /workspace form of that path (the stderr lines of
 * a real turn).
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

    /**
     * @return array<string, mixed>
     */
    protected function buildExecAnswer(int $exitCode, string $stderrHead, string $cwd = self::CWD): array
    {
        return ['exitCode' => $exitCode, 'cwd' => $cwd, 'stderr' => ['head' => $stderrHead, 'tail' => '']];
    }
}
