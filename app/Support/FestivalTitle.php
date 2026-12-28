<?php

namespace App\Support;

/** A festival's name with its year, once: many names already end in the year. */
final class FestivalTitle
{
    public static function of(?string $name, string|int|null $year): string
    {
        $name = trim((string) $name);
        $year = trim((string) $year);
        $marathi = strtr($year, ['0' => '०', '1' => '१', '2' => '२', '3' => '३', '4' => '४', '5' => '५', '6' => '६', '7' => '७', '8' => '८', '9' => '९']);
        if ($year === '' || str_contains($name, $year) || str_contains($name, $marathi)) {
            return $name;
        }

        return trim($name.' '.$year);
    }
}
