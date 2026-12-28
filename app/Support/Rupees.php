<?php

namespace App\Support;

/**
 * Amounts as people in India read them: ₹1,25,000 and ₹1,500.50.
 */
final class Rupees
{
    public static function format(float $amount, string $symbol = '₹'): string
    {
        $paise = (int) round(abs($amount) * 100);
        $whole = (string) intdiv($paise, 100);
        if (strlen($whole) > 3) {
            $whole = preg_replace('/\B(?=(\d{2})+$)/', ',', substr($whole, 0, -3)).','.substr($whole, -3);
        }
        $rest = $paise % 100;

        return ($amount < 0 && $paise > 0 ? '-' : '').$symbol.$whole.($rest ? sprintf('.%02d', $rest) : '');
    }
}
