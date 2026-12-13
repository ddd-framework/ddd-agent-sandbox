<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox\Domain\Sandboxes\Drive;

use DDD\Tests\AgentSandbox\Fakes\Drive\BatchGrantingFakeDriveContentGrantsService;
use DDD\Tests\AgentSandbox\Fakes\Drive\FakeDriveBlobsService;
use DDD\Tests\AgentSandbox\Fakes\Drive\FakeDriveContentGrantsService;

/** The fake methods the request-count test names */
class FakeDriveCallLogMethods
{
    public const string BLOB_FIND = FakeDriveBlobsService::class . '::find';

    public const string SINGLE_GRANT = FakeDriveContentGrantsService::class . '::createWorkspaceRestoreGrant';

    public const string BATCH_GRANTS = BatchGrantingFakeDriveContentGrantsService::class . '::createWorkspaceRestoreGrants';
}
