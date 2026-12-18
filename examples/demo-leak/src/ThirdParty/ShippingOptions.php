<?php

namespace App\ThirdParty;

// Stands in for a library: igor.json keeps src/ThirdParty/ out of the audit, like vendor/
class ShippingOptions
{
    private array $carriers;

    public function __construct()
    {
        $this->carriers = [
            'standard' => 'Standard delivery (3 to 5 days)',
            'express' => 'Express delivery (24h)',
            'pickup' => 'Pickup point',
        ];
    }

    public function removeCarrier(string $code): void
    {
        unset($this->carriers[$code]);
    }

    public function getCarriers(): array
    {
        return $this->carriers;
    }
}
