<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Domain\CloudDrive\Entities\Contexts\DriveCallContext;
use DDD\Domain\CloudDrive\Services\DriveCallContextsService;
use DDD\Domain\Common\Entities\Accounts\Account;
use DDD\Domain\Common\Entities\Roles\Roles;
use DDD\Infrastructure\Services\AuthService;
use DDD\Infrastructure\Services\DDDService;
use DDD\Tests\AgentSandbox\Fakes\Drive\TestableSandboxDriveWorkspaceStoreService;
use PHPUnit\Framework\TestCase;

/**
 * `runAsOperator()` sends every drive call as the operator's USER context, also where the caller
 * switched the entity rights off (a worker); a SYSTEM lookup inside names itself.
 */
class SandboxDriveOperatorContextTest extends TestCase
{
    protected function tearDown(): void
    {
        $noAccount = null;
        AuthService::instance()->setAccount($noAccount);
        parent::tearDown();
    }

    public function testDriveCallsOfTheOperatorGoOutAsItsUserContextEvenWithRightsOff(): void
    {
        $operatorAccount = new Account();
        $operatorAccount->id = 3;
        $operatorAccount->roles = new Roles();
        AuthService::instance()->setAccount($operatorAccount);
        /** @var DriveCallContextsService $driveCallContextsService */
        $driveCallContextsService = DDDService::instance()->getService(DriveCallContextsService::class);
        $driveStore = new TestableSandboxDriveWorkspaceStoreService();

        DDDService::instance()->deactivateEntityRightsRestrictions();
        try {
            [$operatorContext, $systemContext] = $driveStore->runAsOperator(3, fn(): array => [
                $driveCallContextsService->buildCurrentCallContext(),
                $driveCallContextsService->runAsSystem(TestableSandboxDriveWorkspaceStoreService::SYSTEM_JOB, fn(): DriveCallContext => $driveCallContextsService->buildCurrentCallContext()),
            ]);
            $isSystemAfterwards = $driveCallContextsService->isSystemCall();
        } finally {
            DDDService::instance()->restoreEntityRightsRestrictionsStateSnapshot();
        }

        self::assertSame(DriveCallContext::MODE_USER, $operatorContext->mode);
        self::assertSame('account:3', $operatorContext->principalKey);
        self::assertSame(DriveCallContext::MODE_SYSTEM, $systemContext->mode);
        self::assertSame('system:sandbox', $systemContext->principalKey);
        self::assertTrue($isSystemAfterwards, 'outside runAsOperator the rights-off state is SYSTEM again');
    }
}
