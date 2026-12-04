<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Fakes\Service;

/** The workspace service over the service transport with a tiny inline budget: larger files go up by PUT after the restore */
class SmallInlineServiceTransportSandboxWorkspacesService extends ServiceTransportSandboxWorkspacesService
{
    public const int INLINE_RESTORE_BYTES = 16;
}
