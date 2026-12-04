<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes;

use DDD\Domain\AI\Entities\Sandboxes\SandboxWorkspaceZones;
use DDD\Tests\AgentSandbox\Fakes\TestableSandboxWorkspacesService;
use PHPUnit\Framework\TestCase;

/**
 * A command that ends its shell (`… || { echo "MISSING: $1"; exit 1; }`) leaves no cwd: the runner answers the dead
 * shell's start directory (/workspace), although the command ran in the conversation's work directory. Before, that
 * cwd was shown ("exit 1 · cwd /workspace" while the relative paths were looked up in work/conversation-1/) and kept
 * for the next command, which then ran in /workspace: the same relative command failed once and passed the next time.
 */
class SandboxShellExitCwdTest extends TestCase
{
    public function testACommandThatEndsItsShellAnswersAndKeepsTheCwdItRanIn(): void
    {
        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;
        $workDirectory = '/workspace/' . SandboxWorkspaceZones::buildWorkDirectoryOfConversation('conversation-1');

        $exitedRun = $sandboxWorkspacesService->runShellCommand('space-1', 'conversation-1', 'test -f entwurf1.txt || exit 1', 30, false);

        self::assertSame($workDirectory, end($fakeRunner->executedCwds), 'the first command runs in the work directory');
        self::assertSame(1, $exitedRun->execAnswer['exitCode']);
        self::assertSame($workDirectory, $exitedRun->execAnswer['cwd'], 'the answer names where the relative paths were looked up');

        $sandboxWorkspacesService->runShellCommand('space-1', 'conversation-1', 'test -f entwurf1.txt', 30, false);

        self::assertSame($workDirectory, end($fakeRunner->executedCwds), 'the next command runs where the first one ran');
    }

    public function testACommandThatKeepsItsShellTakesOverTheCwdItEndedIn(): void
    {
        $sandboxWorkspacesService = new TestableSandboxWorkspacesService();
        $fakeRunner = $sandboxWorkspacesService->fakeSandboxRunnerClientService;

        $sandboxWorkspacesService->runShellCommand('space-1', 'conversation-1', 'echo a > b.txt', 30, false);
        $workDirectory = end($fakeRunner->executedCwds);
        $sandboxWorkspacesService->runShellCommand('space-1', 'conversation-1', 'echo c > d.txt', 30, false);

        self::assertSame($workDirectory, end($fakeRunner->executedCwds));
    }
}
