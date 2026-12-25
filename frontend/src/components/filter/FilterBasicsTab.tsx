import clsx from 'clsx'
import { useTranslation } from '../../i18n'
import type { SortState, SortField } from '../../store'
import type {
  FilterState,
  FilterActions,
  StatusFilter,
  SeriesStatusFilter,
} from './types'
import {
  relevanceSortOption,
  sortOptions,
  statusFilters,
  typeFilters,
  seriesStatusFilters,
} from './types'
import s from '../FilterDrawer.module.css'

interface FilterBasicsTabProps {
  filter: FilterState
  actions: FilterActions
  sort: SortState
  onSortChange: (sort: SortState) => void
  isSearchActive: boolean
}

export function FilterBasicsTab({
  filter,
  actions,
  sort,
  onSortChange,
  isSearchActive,
}: FilterBasicsTabProps) {
  const { t } = useTranslation()
  const showSeriesStatus = filter.type === 'series'
  const visibleSortOptions = isSearchActive ? [relevanceSortOption, ...sortOptions] : sortOptions
  const isRelevanceSort = sort.field === 'relevance'
  const isSortActive = isSearchActive
    ? !isRelevanceSort
    : (sort.field !== 'updated_at' || sort.order !== 'desc')

  return (
    <div className={s.tabPane}>
      <div className={s.filterRow}>
        <div className={s.sortCombo}>
          <select
            aria-label={t('search.sortBy')}
            className={clsx(s.select, s.sortSelect, isSortActive && s.selectActive)}
            value={sort.field}
            onChange={(e) => {
              const field = (e.target as HTMLSelectElement).value as SortField
              const opt = visibleSortOptions.find((o) => o.field === field)
              onSortChange({ field, order: opt ? opt.defaultOrder : 'desc' })
            }}
          >
            {visibleSortOptions.map((opt) => (
              <option key={opt.field} value={opt.field}>
                {t('search.sortPrefix', { label: t(opt.labelKey) })}
              </option>
            ))}
          </select>
          <button
            type="button"
            disabled={isRelevanceSort}
            className={clsx(s.orderBtn, !isRelevanceSort && sort.order === 'asc' && s.orderBtnAsc)}
            title={isRelevanceSort ? t('search.descending') : (sort.order === 'asc' ? t('search.ascending') : t('search.descending'))}
            aria-label={isRelevanceSort ? t('search.descending') : (sort.order === 'asc' ? t('search.ascending') : t('search.descending'))}
            onClick={() => onSortChange({ field: sort.field, order: sort.order === 'asc' ? 'desc' : 'asc' })}
          >
            {!isRelevanceSort && sort.order === 'asc' ? '↑' : '↓'}
          </button>
        </div>
      </div>

      <div className={clsx(s.filterRow, s.twoColRow)}>
        {/* Status Select */}
        <select
          aria-label={t('search.filterStatus')}
          className={clsx(s.select, s.statusSelect, filter.status !== null && s.selectActive)}
          value={filter.status ?? ''}
          onChange={(e) => {
            const val = (e.target as HTMLSelectElement).value
            actions.onStatusChange(val ? (val as StatusFilter) : null)
          }}
        >
          <option value="">{t('search.statusAll')}</option>
          {statusFilters
            .filter((f) => f.id !== null)
            .map((f) => (
              <option key={f.id} value={f.id!}>
                {t('search.statusPrefix', { label: t(f.labelKey) })}
              </option>
            ))}
        </select>

        {/* Type Segmented Control + Anime */}
        <div className={s.typeGroup}>
          <div className={s.segmentedControl} role="group" aria-label={t('search.filterType')}>
            {typeFilters.map((f) => (
              <button
                key={f.labelKey}
                type="button"
                className={clsx(s.segmentBtn, filter.type === f.id && s.segmentBtnActive)}
                onClick={() => actions.onTypeChange(f.id)}
              >
                {t(f.labelKey)}
              </button>
            ))}
          </div>
          <button
            type="button"
            className={clsx(s.animePill, filter.isAnime && s.animePillActive)}
            title={t('search.filterAnime')}
            aria-pressed={filter.isAnime}
            onClick={() => actions.onIsAnimeChange(!filter.isAnime)}
          >
            <span>⛩</span>
          </button>
        </div>
      </div>

      {showSeriesStatus && (
        <div className={s.filterRow}>
          <select
            aria-label={t('search.filterSeriesStatus')}
            className={clsx(s.select, filter.seriesStatus !== null && s.selectActive)}
            value={filter.seriesStatus ?? ''}
            onChange={(e) => {
              const val = (e.target as HTMLSelectElement).value
              actions.onSeriesStatusChange(val ? (val as SeriesStatusFilter) : null)
            }}
          >
            <option value="">{t('search.seriesStatusAll')}</option>
            {seriesStatusFilters
              .filter((f) => f.id !== null)
              .map((f) => (
                <option key={f.id} value={f.id!}>
                  {t('search.seriesPrefix', { label: t(f.labelKey) })}
                </option>
              ))}
          </select>
        </div>
      )}
    </div>
  )
}
