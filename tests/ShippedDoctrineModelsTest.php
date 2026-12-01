<?php

declare(strict_types=1);

namespace DDD\Tests\AgentSandbox;

use DDD\Testing\Modules\ShippedDoctrineModelsTestCase;

/** Every concrete DB repository of the package ships the Doctrine model it names */
class ShippedDoctrineModelsTest extends ShippedDoctrineModelsTestCase
{
    protected function getPackageRootDirectory(): string
    {
        return dirname(__DIR__);
    }
}
