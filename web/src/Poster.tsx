export function Poster({
	src,
	loading,
	className,
}: {
	src: string;
	loading?: "lazy";
	className: string;
}) {
	return (
		<img
			src={src}
			alt=""
			loading={loading}
			onError={(event) => {
				event.currentTarget.hidden = true;
			}}
			className={className}
		/>
	);
}
